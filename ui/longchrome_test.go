package ui

import (
	"image"
	"testing"
	"time"

	"browser/gfx/text"
)

func TestLongChromeCost(t *testing.T) {
	fonts := text.NewFontDB()
	for _, n := range []int{1000, 5000} {
		b := &Browser{fonts: fonts, scale: 1, w: 1280, h: 800}
		b.face = fonts.Match([]string{"sans-serif"}, 400, text.StyleNormal, 100)
		b.buf = image.NewRGBA(image.Rect(0, 0, b.w, b.h))
		for i, s := range largeSession(n).Tabs {
			x := &tab{title: s.Title, url: s.URL}
			x.x.lastActive = time.Unix(int64(i), 0)
			x.x.disc = &discardState{restored: true, title: s.Title, url: s.URL}
			b.tabs = append(b.tabs, x)
		}
		b.active = n / 2
		b.tx.follow = true
		avg := func(fn func()) time.Duration {
			fn()
			start := time.Now()
			for i := 0; i < 5; i++ {
				fn()
			}
			return time.Since(start) / 5
		}
		strip := avg(func() { b.paintTabStrip(b.painter(b.buf)) })
		b.tx.search = &tabSearch{text: []rune("article")}
		search := avg(func() {
			r := b.searchResults()
			if len(r) != n || r[0] != b.cur() || r[1] != b.tabs[n-1] {
				t.Fatal("incorrect order")
			}
		})
		b.w, b.h = 390, 844
		b.buf = image.NewRGBA(image.Rect(0, 0, b.w, b.h))
		b.ph.sw.open = true
		b.swScrollTo(b.cur())
		phone := avg(func() { b.ph.sw.dirty = true; b.paintTabSwitcher(image.Rectangle{}) })
		t.Logf("tabs=%d strip=%v search=%v switcher=%v", n, strip, search, phone)
	}
}

func TestLongPinnedTabs(t *testing.T) {
	b := &Browser{w: 800, h: 600, scale: 1}
	for i := 0; i < 1000; i++ {
		x := new(tab)
		x.x.pinned = true
		b.tabs = append(b.tabs, x)
	}
	b.active = len(b.tabs) - 1
	b.tx.follow = true
	l := b.layoutStrip()
	r := l.tabs[b.active]
	if r.Max.X > l.plus.Min.X || r.Min.X < 0 || !l.overflow {
		t.Fatalf("unreachable pin %v plus %v", r, l.plus)
	}
}
