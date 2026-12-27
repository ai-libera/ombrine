package engine

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"browser/media/mediatest"
)

func TestDiscardTraversalIsolation(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.URL.Path == "/first" && requests.Add(1) == 2 {
			http.Redirect(w, r, "/other", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<!doctype html><body style="height:3000px"><script>
 if (history.state) document.body.id="leak"
 </script>`))
	}))
	defer srv.Close()
	tp := newWebPage(t)
	url := srv.URL + "/first"
	tp.load(url)
	tp.Eval(`history.replaceState({draft:1},"")`)
	tp.idle()
	var s *DiscardState
	tp.do(func(d *Doc) {
		d.TextScrollTo(500)
		s = d.CaptureDiscard(false, nil)
		if private := d.CaptureDiscard(true, nil); private == nil || private.history != nil {
			t.Error("private history captured")
		}
	})
	if s == nil || s.history == nil || s.y != 500 {
		t.Fatalf("missing source state %+v", s)
	}
	next := newWebPage(t)
	var applied atomic.Bool
	next.RestoreDiscard(nil, 0, *s, func(*Doc) { applied.Store(true) })
	next.waitFor("redirect", func(d *Doc) bool { return d.Loaded() && d.URL() == srv.URL+"/other" })
	check := func(d *Doc) {
		_, y := d.Scroll()
		if y != 0 || applied.Load() || d.Document().Body().GetAttr("id") == "leak" {
			t.Errorf("stale data at %s", d.URL())
		}
	}
	next.do(check)
	next.load(url)
	next.do(check)
}

func TestDiscardSameURLReplacement(t *testing.T) {
	t.Parallel()
	started := make(chan struct{})
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			close(started)
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
			return
		}
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<title>replacement</title><body style='height:3000px'>"))
	}))
	defer srv.Close()
	tp := newTestPage(t, false)
	var applied atomic.Bool
	url := srv.URL + "/"
	tp.RestoreDiscard(nil, 0, DiscardState{url: url, y: 500}, func(*Doc) { applied.Store(true) })
	select {
	case <-started:
	case <-time.After(testTimeout):
		t.Fatal("missing initial request")
	}
	tp.Navigate(url)
	tp.waitFor("replacement", func(d *Doc) bool { return d.Loaded() && d.URL() == url })
	tp.do(func(d *Doc) {
		_, y := d.Scroll()
		if applied.Load() || y != 0 {
			t.Error("replacement consumed discard data")
		}
	})
}

func TestDiscardMediaPosition(t *testing.T) {
	t.Parallel()
	for _, preload := range []string{"auto", "none"} {
		t.Run(preload, func(t *testing.T) { testDiscardMediaPosition(t, preload) })
	}
}

func testDiscardMediaPosition(t *testing.T, preload string) {
	mediatest.Register()
	file := mediatest.File(mediatest.Spec{Video: true, W: 64, H: 32, FPS: 10, Duration: 5 * time.Second})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/m.fake" {
			w.Header().Set("Content-Type", "video/x-fake")
			w.Header().Set("Accept-Ranges", "bytes")
			w.Write(file)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<!doctype html><video id="v" preload="` + preload + `" src="/m.fake"></video>`))
	}))
	defer srv.Close()
	tp := newWebPage(t)
	tp.load(srv.URL + "/")
	if preload == "none" {
		tp.do(func(d *Doc) { d.ds.mediaWin().MediaCommand(d.Document().GetElementByID("v"), "play", 0) })
	}
	tp.waitFor("metadata", func(d *Doc) bool {
		st, ok := d.ds.mediaWin().MediaElementState(d.Document().GetElementByID("v"))
		return ok && st.ReadyState >= 1
	})
	var src string
	var pos float64
	tp.do(func(d *Doc) {
		n := d.Document().GetElementByID("v")
		d.ds.mediaWin().MediaCommand(n, "pause", 0)
		d.ds.mediaWin().MediaCommand(n, "seek", 2)
		src, pos = d.DiscardMedia(n)
	})
	if src != srv.URL+"/m.fake" || pos != 2 {
		t.Fatalf("captured %q at %g", src, pos)
	}
	next := newWebPage(t)
	next.RestoreDiscard(nil, 0, DiscardState{url: srv.URL + "/"}, func(d *Doc) {
		n := d.Document().GetElementByID("v")
		d.RestoreDiscardMedia(n, src+"?changed", 1)
		d.RestoreDiscardMedia(n, src, pos)
	})
	if preload == "none" {
		next.waitFor("restored deferred video", func(d *Doc) bool { return d.Loaded() && d.URL() == srv.URL+"/" })
		next.do(func(d *Doc) {
			n := d.Document().GetElementByID("v")
			w := d.ds.mediaWin()
			if st, ok := w.MediaElementState(n); !ok || !st.Paused || st.ReadyState != 0 {
				t.Error("unexpected preload or autoplay")
			}
			if u, t0 := d.DiscardMedia(n); u != src || t0 != pos {
				t.Errorf("pending position lost before play: %q %g", u, t0)
			}
			w.MediaCommand(n, "play", 0)
		})
		next.waitFor("playing after metadata", func(d *Doc) bool {
			st, ok := d.ds.mediaWin().MediaElementState(d.Document().GetElementByID("v"))
			if !ok || st.ReadyState < 3 || st.Seeking || st.Paused {
				return false
			}
			if st.Current < 2 {
				t.Errorf("play resumed at %g, want at least 2", st.Current)
			}
			return true
		})
		return
	}
	next.waitFor("restored paused video", func(d *Doc) bool {
		if !d.Loaded() || d.URL() != srv.URL+"/" {
			return false
		}
		st, ok := d.ds.mediaWin().MediaElementState(d.Document().GetElementByID("v"))
		return ok && st.Paused && !st.Seeking && st.Current == 2
	})
}

func TestDiscardHistoryFirstScript(t *testing.T) {
	t.Parallel()
	srv := newServer(t, map[string]string{"/p": `<!doctype html><script>window.firstState=history.state</script>`})
	tp := newWebPage(t)
	tp.load(srv.URL + "/p")
	tp.Eval(`history.replaceState({step:3},"")`)
	tp.idle()
	var s *DiscardState
	tp.do(func(d *Doc) { s = d.CaptureDiscard(false, nil) })
	if s == nil || s.history == nil {
		t.Fatal("missing history state")
	}
	next := newWebPage(t)
	next.RestoreDiscard(nil, 0, *s, nil)
	next.waitFor("loaded", func(d *Doc) bool { return d.Loaded() && d.URL() == srv.URL+"/p" })
	if got := evalJS(next, "[window.firstState,history.state]"); got != `[{"step":3},{"step":3}]` {
		t.Errorf("restored states %s", got)
	}
}
