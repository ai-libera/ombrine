package engine

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"browser/netload"
	"browser/profile"
)

// TEST-01 / STATE-05: clearing browsing data while a page has an in-flight
// script fetch carrying Set-Cookie and Cache-Control must not resurrect the
// cleared cookies or HTTP cache entry, and must clear site storage cleanly,
// while subsequent post-clear work succeeds.
func TestClearDataVsInFlightWork(t *testing.T) {
	t.Parallel()
	started := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/page":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`<!doctype html><title>p1</title><script>
				localStorage.setItem('k', 'pre-clear');
				fetch('/slow').then(r => r.text()).then(t => { document.title = 'done:' + t; });
			</script>`))
		case "/slow":
			close(started)
			<-release
			w.Header().Set("Cache-Control", "public, max-age=3600")
			http.SetCookie(w, &http.Cookie{Name: "inflight_sid", Value: "stale", Path: "/"})
			w.Write([]byte("slow-ok"))
		case "/after":
			w.Header().Set("Cache-Control", "public, max-age=3600")
			http.SetCookie(w, &http.Cookie{Name: "after_sid", Value: "fresh", Path: "/"})
			w.Write([]byte("after-ok"))
		default:
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`<!doctype html><title>p2</title>`))
		}
	}))
	defer srv.Close()

	prof := profile.OpenInMemory()
	defer prof.Close()
	ld := prof.NewLoader()
	ld.AllowPrivateNetwork = true

	tp := newWebPage(t, func(c *Config) {
		c.Profile = prof
		c.Loader = ld
	})

	// 1. Navigate to /page, which writes localStorage and starts in-flight fetch('/slow').
	tp.Navigate(srv.URL + "/page")
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for in-flight fetch(/slow) to start")
	}

	// 2. While /slow is in flight, clear cookies, HTTP cache, network state, and site data.
	prof.Cookies().Clear()
	prof.Cache().Clear()
	prof.ClearNetworkState()
	prof.ClearAllSiteData()

	// 3. Release /slow and wait for it to finish in the page.
	close(release)
	tp.waitFor("in-flight fetch completion", func(d *Doc) bool {
		return d.Document() != nil && d.Document().Title() == "done:slow-ok"
	})

	// 4. Verify in-flight /slow did NOT resurrect cookies or cache, and localStorage is empty.
	if cs := prof.Cookies().All(); len(cs) != 0 {
		t.Fatalf("in-flight fetch resurrected cookies after clear: %+v", cs)
	}
	if prof.Cache().Len() != 0 {
		t.Fatalf("in-flight fetch repopulated HTTP cache after clear: len=%d", prof.Cache().Len())
	}
	u, _ := url.Parse(srv.URL + "/page")
	if area := prof.LocalStorage(u.Scheme + "://" + u.Host); area != nil {
		if _, ok := area.Get("k"); ok {
			t.Fatal("cleared localStorage key was still present")
		}
	}

	// 5. Control line: a new post-clear fetch sets cookies and caches normally.
	afterURL, _ := url.Parse(srv.URL + "/after")
	if _, err := ld.Fetch(context.Background(), netload.Request{URL: afterURL, Dest: netload.DestDocument}); err != nil {
		t.Fatalf("post-clear fetch failed: %v", err)
	}
	if cs := prof.Cookies().All(); len(cs) != 1 || cs[0].Name != "after_sid" {
		t.Fatalf("post-clear cookies = %+v, want [after_sid=fresh]", cs)
	}
	if prof.Cache().Len() == 0 {
		t.Fatal("post-clear fetch did not populate cache")
	}
}
