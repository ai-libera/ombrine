package ui

import (
	"context"
	"testing"
	"time"

	"browser/engine"
	"browser/platform"
	"browser/platform/headless"
)

// TestDiscardRestoresScrollWithoutJS verifies that reactivating a discarded
// tab restores its saved scroll position even when JavaScript is disabled.
func TestDiscardRestoresScrollWithoutJS(t *testing.T) {
	srv := tabServer(t)
	h := &tabsHarness{t: t, win: headless.New(800, 600), done: make(chan error, 1)}
	cfg := Config{
		Home:      srv.URL + "/form",
		Window:    h.win,
		Width:     800,
		Height:    530,
		Scripting: false,
		Quiet:     true,
	}
	started := make(chan *Browser, 1)
	go func() {
		h.done <- run(cfg, func(b *Browser) { started <- b })
	}()
	h.b = <-started
	t.Cleanup(h.stop)

	h.waitFor("form loaded", func() bool { return tabTitle(h.b.cur()) == "Form" && !h.b.cur().loading })
	var form *tab
	h.on(func() { form = h.b.cur() })

	// Scroll via user wheel input (works with Scripting: false).
	for i := 0; i < 15; i++ {
		form.page.SendInput(platform.WheelEvent{X: 400, Y: 300, DY: 120})
	}
	waitUntil(t, "scrolled down", func() bool {
		y := 0.0
		doc(t, form, func(d *engine.Doc) { _, y = d.Scroll() })
		return y > 800
	})

	// Open a second tab so form is in the background, then discard form.
	h.on(func() { h.b.newTab(srv.URL + "/p/1") })
	h.waitFor("second tab", func() bool { return tabTitle(h.b.cur()) == "P1" && !h.b.cur().loading })
	h.on(func() {
		if !h.b.discardTab(form) {
			t.Fatal("discardTab returned false")
		}
	})
	h.waitFor("form discarded", func() bool { return form.x.disc != nil })
	h.on(func() {
		if form.x.disc.scrollY <= 800 {
			t.Fatalf("saved scrollY = %v, want > 800", form.x.disc.scrollY)
		}
	})

	// Reactivate the discarded tab and verify scroll position is restored without JS.
	h.on(func() { h.b.switchTab(h.b.tabIndex(form)) })
	h.waitFor("form reactivated", func() bool { return form.x.disc == nil })
	deadline := time.Now().Add(5 * time.Second)
	var gotY float64
	for time.Now().Before(deadline) {
		loaded := false
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		form.page.Do(ctx, func(d *engine.Doc) {
			loaded = d.Loaded()
			_, gotY = d.Scroll()
		})
		cancel()
		if loaded && gotY > 800 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("scrollY after restoring discarded tab with Scripting=false = %v, want > 800", gotY)
}

func TestDiscardIncompleteNumber(t *testing.T) {
	srv := tabServer(t)
	h := startTabs(t, Config{Home: srv.URL + "/text"}, false)
	h.waitFor("text", func() bool { return tabTitle(h.b.cur()) == "Text" && !h.b.cur().loading })
	var tab *tab
	h.on(func() { tab = h.b.cur() })
	doc(t, tab, func(d *engine.Doc) {
		n := byID(d, "t")
		n.SetAttribute("type", "number")
		n.SetEditText("-")
		n.CommitEdit()
		if _, ok := captureDocState(d, false); ok {
			t.Error("discard would lose incomplete number")
		}
	})
}
