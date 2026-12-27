package ui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"browser/internal/geom"
	"browser/platform"
	"browser/platform/headless"
)

func TestPullRefreshReloadOnce(t *testing.T) {
	var requests atomic.Int32
	resume := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		n := requests.Add(1)
		if n == 2 {
			select {
			case <-resume:
			case <-time.After(3 * time.Second):
			}
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprintf(w, `<!doctype html><meta name=viewport content="width=device-width"><title>load%d</title><body style="margin:0;background:#eff5fa"><div style="height:2000px;padding:24px"><h1>Reading list</h1><p>Saved articles</p></div><script>addEventListener("touchmove",e=>e.preventDefault(),{passive:true})</script>`, n)
	}))
	t.Cleanup(srv.Close)
	tw := &rawTouchWin{Window: headless.New(390, 780)}
	h := &uiHarness{t: t, win: tw.Window, done: make(chan error, 1)}
	started := make(chan *Browser, 1)
	go func() {
		h.done <- run(Config{Window: tw, Home: srv.URL + "/", Width: 390, Height: 710, Scripting: true, Quiet: true}, func(b *Browser) { started <- b })
	}()
	h.b = <-started
	t.Cleanup(h.quit)
	h.waitTitle("load1")
	waitUntil(t, "phone page loaded", func() bool {
		var ready bool
		h.call(func() { ready = h.b.phoneLayout() && !h.b.cur().loading })
		return ready
	})
	x, y := h.pagePt(180, 180)
	h.touch(platform.TouchStart, 0, 0, gp(0, x, y))
	h.touch(platform.TouchMove, 16, -1, gp(0, x, y+32))
	if shotDir() != "" {
		time.Sleep(80 * time.Millisecond)
		touchShot(h, "pull")
	}
	h.touch(platform.TouchMove, 30, -1, gp(0, x, y+90))
	if shotDir() != "" {
		time.Sleep(80 * time.Millisecond)
		touchShot(h, "armed")
	}
	h.touch(platform.TouchEnd, 60, 0, gp(0, x, y+90))
	waitUntil(t, "reload request", func() bool { return requests.Load() > 1 })
	if shotDir() != "" {
		time.Sleep(125 * time.Millisecond)
		touchShot(h, "loading")
	}
	resume <- struct{}{}
	h.waitTitle("load2")
	time.Sleep(100 * time.Millisecond)
	if n := requests.Load(); n != 2 {
		t.Fatalf("got %d requests, want initial load and one reload", n)
	}
	if n := tw.haptics.Load(); n != 1 {
		t.Errorf("got %d threshold ticks", n)
	}
}

func TestPullRefreshBeforeUnload(t *testing.T) {
	var loads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		loads.Add(1)
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!doctype html><meta name=viewport content="width=device-width"><title>Draft</title>
<body style="margin:0;height:2000px;background:#1166cc">
<script>addEventListener("beforeunload", e => e.preventDefault())</script>`)
	}))
	t.Cleanup(srv.Close)
	h := startTouch(t, 390, 780, 1, true, Config{Home: srv.URL + "/"})
	h.waitTitle("Draft")
	b := h.b
	waitUntil(t, "draft loaded", func() (ok bool) {
		h.call(func() { ok = !b.cur().loading })
		return
	})
	h.clickAt(180, 180) // sticky activation
	send := func(e platform.TouchEvent) { h.call(func() { b.handle(e) }) }
	send(gev(platform.TouchStart, 0, 0, gp(0, 180, 180)))
	send(gev(platform.TouchMove, 16, -1, gp(0, 180, 270)))
	waitUntil(t, "armed indicator painted", func() (ok bool) {
		h.call(func() { ok = b.tch.pull.armed && len(b.tch.ov.drawn) > 0 })
		return
	})
	send(gev(platform.TouchEnd, 32, 0, gp(0, 180, 270)))
	waitUntil(t, "beforeunload", func() (ok bool) {
		h.call(func() { d := b.cur().dialog; ok = d != nil && d.req.Kind == "beforeunload" })
		return
	})
	check := func(stage string) {
		h.call(func() {
			b.render()
			if b.tch.pull.t != nil || b.tch.pull.timer != nil {
				t.Errorf("%s: pull still active", stage)
			}
			for _, dy := range []int{5, 20} { // scrim and empty top padding of the box
				y := b.ch + dy
				got, want := b.buf.RGBAAt(b.w/2, y), b.buf.RGBAAt(100, y)
				if got != want {
					t.Errorf("%s at y=%d: center %v, outside indicator %v", stage, y, got, want)
				}
			}
		})
	}
	check("prompt opened")
	time.Sleep(1100 * time.Millisecond) // past the spinner fallback
	check("prompt still open")
	h.key("Escape", "", 0)
	h.call(func() {
		if b.cur().dialog != nil || b.cur().title != "Draft" || loads.Load() != 1 {
			t.Error("Stay did not preserve the draft")
		}
	})
}

func TestPullRefreshGeometryAndTeardown(t *testing.T) {
	tab1 := &tab{}
	b := &Browser{tabs: []*tab{tab1}, w: 390, h: 780, ch: 56}
	b.ph.on = true
	timer := time.NewTimer(time.Minute)
	defer timer.Stop()
	b.tch.pull = pullIndicator{t: tab1, timer: timer, spinning: true}
	if b.pullRect() != (geom.Rect{}) {
		t.Error("indicator with zero scale")
	}
	b.scale, b.w = 1, 0
	if b.pullRect() != (geom.Rect{}) {
		t.Error("indicator with zero width")
	}
	b.w = 390
	b.forgetTab(tab1)
	if running := timer.Stop(); b.tch.pull.t != nil || running {
		t.Error("closed tab retained its indicator or timer")
	}
}
