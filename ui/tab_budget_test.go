package ui

import (
	"image"
	"testing"

	"browser/engine"
	"browser/internal/geom"
	"browser/profile"
)

func TestTabBudgetActions(t *testing.T) {
	srv, _ := sessionServer(t)
	h := startTabs(t, Config{Home: srv.URL + "/first"}, false)
	b := h.b
	h.waitFor("first page", func() bool { return b.cur().title == "T/first" && !b.cur().loading })
	h.on(func() {
		for i := 1; i < 40; i++ {
			b.newRestoredTab(profile.SessionTab{URL: srv.URL + "/restored"}, 1)
		}
		for i := 1; i <= 32; i++ {
			b.switchTab(i)
		}
		b.closeTab(32)
		if len(b.fx.closed) != 1 {
			t.Errorf("closed entries %d", len(b.fx.closed))
			return
		}
		b.reopenClosedTab()
		if len(b.tabs) != 40 || len(b.fx.closed) != 0 || b.active != 32 {
			t.Errorf("after reopening: tabs=%d closed=%d active=%d", len(b.tabs), len(b.fx.closed), b.active)
		}
		if b.newTab("about:settings") == nil {
			t.Error("Settings refused")
		}
		n := len(b.tabs)
		b.openTabFromPage(engine.NewTabRequest{URL: srv.URL + "/automatic", Initiator: srv.URL, WithoutActivation: true})
		if len(b.tabs) != n {
			t.Error("automatic popup exceeded budget")
		}
		b.openTabFromPage(engine.NewTabRequest{URL: srv.URL + "/link", Initiator: srv.URL})
		if len(b.tabs) != n+1 {
			t.Error("link refused")
		}
	})
}

func TestTabBudgetFullWindow(t *testing.T) {
	b := &Browser{tabs: make([]*tab, maxTabs)}
	b.fx.closed = []closedTab{{url: "https://example.test/"}}
	b.reopenClosed(0)
	if len(b.fx.closed) != 1 {
		t.Fatal("lost closed entry when full")
	}
}

func TestTabBudgetDiscard(t *testing.T) {
	srv, _ := sessionServer(t)
	h := startTabs(t, Config{Home: srv.URL + "/first"}, false)
	b := h.b
	var first *tab
	h.waitFor("first page", func() bool { first = b.cur(); return first.title == "T/first" && !first.loading })
	h.on(func() {
		for i := 1; i <= 32; i++ {
			b.newRestoredTab(profile.SessionTab{URL: srv.URL + "/restored"}, 1)
			b.switchTab(i)
		}
		if !first.x.checking {
			t.Error("oldest tab not checked after activation")
		}
	})
	if !t.Failed() {
		h.waitFor("oldest tab discarded", func() bool { return first.x.disc != nil })
	}
}

func TestTabBudgetInteractive(t *testing.T) {
	srv, _ := sessionServer(t)
	h := startTabs(t, Config{Home: srv.URL + "/audio"}, false)
	b := h.b
	h.waitFor("first page", func() bool { return b.cur().title == "T/audio" && !b.cur().loading })
	var audio, idle *tab
	h.on(func() {
		audio = b.cur()
		b.setAudible(audio, true)
		idle = b.newTab(srv.URL + "/idle")
	})
	h.waitFor("second page", func() bool { return idle.title == "T/idle" && !idle.loading })
	h.on(func() {
		b.prof.Prefs().Update(func(p *profile.Prefs) { p.MemorySaver = false })
		for i := 2; i <= 32; i++ {
			if b.newTab("") == nil {
				t.Errorf("refused tab %d", i+1)
				return
			}
		}
	})
	if t.Failed() {
		return
	}
	h.waitFor("eligible background discard", func() bool { return idle.x.disc != nil })
	h.on(func() {
		if audio.x.disc != nil || b.cur().x.disc != nil || b.liveTabs() != 32 {
			t.Error("wrong tabs discarded")
		}
	})
}

func TestTabBudgetThumbs(t *testing.T) {
	b := &Browser{scale: 1}
	r := geom.RectXYWH(0, 0, 4, 4)
	for i := 0; i < 32; i++ {
		x := &tab{snap: image.NewRGBA(image.Rect(0, 0, 4, 4))}
		b.tabs = append(b.tabs, x)
		b.swThumb(x, r)
	}
	b.swThumb(b.tabs[0], r)
	b.swThumb(&tab{snap: image.NewRGBA(image.Rect(0, 0, 4, 4))}, r)
	if len(b.ph.sw.thumbs) != 32 || b.ph.sw.thumbs[b.tabs[0]] == nil || b.ph.sw.thumbs[b.tabs[1]] != nil {
		t.Error("did not evict least recently used thumbnail")
	}
}
