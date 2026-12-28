package ui

import (
	"strings"
	"testing"

	"browser/engine"
	"browser/gfx/text"
	"browser/internal/i18n"
	"browser/platform"
)

func TestScaledChromeGeometry(t *testing.T) {
	h := startTouch(t, 822, 1600, 2, true, Config{})
	h.call(func() {
		b := h.b
		b.cur().url = "https://example.test/"
		for _, phone := range []bool{true, false} {
			b.ph.on = phone
			for _, f := range []float64{1.3, 2} {
				b.a11yp.media.FontScale = f
				p := b.painter(nil)
				m := text.MetricsAt(p.face, p.size)
				line := m.Ascent + m.Descent
				for _, kind := range []popupKind{popupSiteInfo, popupJS, popupShield} {
					b.openPopup(kind, false)
					items := b.popupItems()
					if kind == popupShield {
						// The empty test page has no active filter.
						items = append(items, popItem{kind: itemToggle, label: "Block ads and trackers on this site", hint: "Ads and trackers are blocked"})
					}
					r, rows := b.popupRect(items)
					toggles := 0
					for i, it := range items {
						if it.kind != itemToggle || it.hint == "" {
							continue
						}
						toggles++
						labels, hints := p.popupLines(it, rows[i].W())
						if rows[i].H() < line*float64(len(labels)+len(hints)) {
							t.Errorf("%v %.1f %s: height %v for two %v lines", phone, f, it.label, rows[i].H(), line)
						}
					}
					if toggles == 0 {
						t.Errorf("missing toggle in popup %v", kind)
					}
					if r.Max.Y > b.uiH() {
						t.Errorf("sheet outside viewport: %v", r)
					}
					b.popupEnsureVisible(items, len(items)-1)
					_, rows = b.popupRect(items)
					if rows[len(rows)-1].Max.Y > b.uiH() {
						t.Error("last row unreachable")
					}
					b.closePopup()
				}
				d := &dialogState{req: engine.DialogRequest{Kind: "prompt", Message: "First line\nSecond line", OfferSuppress: true}}
				l := b.dialogLayout(p, d)
				if l.input.H() < line || l.ok.H() < line || l.check.H() < line*float64(len(l.checkLines)) {
					t.Errorf("cramped prompt at %.1f: %+v", f, l)
				}
				if phone {
					msg, _, _ := infoBarRows(b.infoBarRect(0, false))
					if msg.H() < 3*line {
						t.Errorf("message height %v for three %v lines", msg.H(), line)
					}
					if b.swLayout().done.W() < p.measure(i18n.T("common.done", "Done")) {
						t.Error("Done clipped")
					}
				}
			}
		}
		b.ph.on = true
		b.a11yp.media.FontScale = 1
	})
}

func TestScaledPanelScroll(t *testing.T) {
	h := startTouch(t, 720, 620, 2, true, Config{})
	h.call(func() {
		b := h.b
		b.a11yp.media.FontScale = 2
		p := b.painter(nil)
		tab := b.cur()
		scroll := func() {
			b.handle(platform.WheelEvent{X: 360, Y: 310, DY: 4000, DeltaMode: platform.DeltaPixel})
		}
		d := &dialogState{req: engine.DialogRequest{Kind: "prompt", Message: strings.Repeat("Long message\n", 14), OfferSuppress: true}}
		tab.dialog = d
		if b.dialogLayout(p, d).ok.Min.Y < b.uiH() {
			t.Error("expected prompt to overflow")
		}
		scroll()
		if l := b.dialogLayout(p, d); l.ok.Max.Y > b.uiH() || l.ok.Min.Y < float64(b.ch)/b.scale {
			t.Errorf("prompt actions unreachable: %v", l.ok)
		}
		tab.dialog = nil
		bb := &permBubble{tab: tab, pp: &permPending{req: engine.PermissionRequest{TopOrigin: "https://top.example.test", Origin: "https://embed.example.test", StorageAccess: true, CanRemember: true}}}
		b.perm.bubble = bb
		b.permLayout()
		scroll()
		block, _, always := bb.buttonRects()
		if bb.scroll == 0 || block.Max.Y > b.uiH() || always.Min.Y < bb.rowsTop()+bb.line*float64(len(bb.lines)) {
			t.Errorf("permission rows or buttons overlap: %v", bb.rect)
		}
		b.perm.bubble = nil
		pw := &pwBubble{kind: pwBubbleSetup, tab: tab}
		b.pw.bubble = pw
		b.pwLayout()
		scroll()
		_, pass := pw.rows()
		left, right := pw.buttons()
		if pw.scroll == 0 || pass.H() < p.lineHeight(0) || left.Max.Y > b.uiH() || right.Min.Y < pass.Max.Y {
			t.Errorf("password controls: %v %v %v", pass, left, right)
		}
		b.pw.bubble = nil
	})
}

func TestScaledSiteControls(t *testing.T) {
	h := startTouch(t, 822, 1600, 2, true, Config{})
	h.call(func() {
		b := h.b
		b.cur().url = "https://example.test/"
		for _, f := range []float64{1, 1.3, 2} {
			b.a11yp.media.FontScale = f
			b.openPopup(popupSiteInfo, true)
			items := b.popupItems()
			r, rows := b.popupRect(items)
			p := b.painter(nil)
			for i, it := range items {
				if it.kind == itemSep {
					continue
				}
				labels, hints := p.popupLines(it, rows[i].W())
				if n := len(labels) + len(hints); n > 0 && rows[i].H() < float64(n)*p.lineHeight(0)+8 {
					t.Errorf("scale %v row %s clips text", f, it.id)
				}
				if !it.focusable() {
					continue
				}
				b.popupEnsureVisible(items, i)
				_, visible := b.popupRect(items)
				if visible[i].Min.Y < r.Min.Y || visible[i].Max.Y > r.Max.Y {
					t.Errorf("scale %v row %s unreachable", f, it.id)
				}
			}
			b.closePopup()
		}
	})
}

func TestScaledBookmarkEditorNarrowPhone(t *testing.T) {
	h := startTouch(t, 640, 1400, 2, true, Config{})
	h.call(func() {
		b := h.b
		w := &fontWindow{Window: b.win, factor: 1}
		b.win = w
		e := &bmEditor{added: true}
		e.name.set("Edited name")
		b.fx.edit = e
		for _, f := range []float64{1, 1.3, 2, 1} {
			w.factor = f
			b.handle(platform.ExposeEvent{})
			if e.rect.Min.X < 0 || e.rect.Max.X > b.uiW() {
				t.Errorf("scale %v editor outside viewport: %v", f, e.rect)
			}
			left, right := e.buttons()
			if left.Min.X < e.rect.Min.X || right.Max.X > e.rect.Max.X {
				t.Errorf("scale %v editor actions outside panel", f)
			}
			nr, _, _ := e.rows()
			if nr.H() < b.painter(nil).lineHeight(0) {
				t.Errorf("scale %v editor field clips text", f)
			}
			if e.name.text() != "Edited name" {
				t.Fatal("font change lost the edit")
			}
		}
		b.fx.edit = nil
	})
}
