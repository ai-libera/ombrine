package ui

import (
	"image"
	"image/color"
	"math"
	"strings"

	"browser/a11y"
	"browser/engine"
	"browser/internal/geom"
	"browser/internal/i18n"
	"browser/platform"
)

// The dock has its own internal page and event loop. It is never a
// navigation in the inspected tab, nor part of its history or snapshots.
type inspectDock struct {
	page            *engine.Page
	url             string
	height          float64 // UI pixels, including the splitter
	scale           float64
	hidden, focus   bool
	inside, capture bool
	drag, overBar   bool
	offset          int
	cursor          platform.Cursor
	caret           image.Rectangle
	caretOK         bool
	axID            a11y.NodeID
	part            int // focused part of the dock
}

const dockBar = 24

func (b *Browser) canDock() bool {
	return !singleWindowPlatform() && !b.phoneLayout() && !b.fullscreen && float64(b.h-b.ch) >= 280*b.scale && float64(b.w-b.pageX()-b.assistPageDevW()) >= 360*b.scale
}

func (b *Browser) activeDock() *inspectDock {
	if t := b.cur(); t != nil && t.dock != nil && b.canDock() {
		return t.dock
	}
	return nil
}

func (b *Browser) dockFocused() bool {
	d := b.activeDock()
	return d != nil && d.focus && !b.addrFocus && !b.winHidden
}

func (b *Browser) focusInspectDock(part int) {
	d := b.activeDock()
	if d == nil || b.winHidden {
		return
	}
	if !b.dockFocused() || b.focusedItem() != "" {
		b.setChromeFocus("")
	}
	if !d.focus || d.part != part {
		d.focus, d.part = true, part
		b.dirtyCh, b.dirtyPg = true, true
		b.updateTextInputRect()
	}
}

func (b *Browser) dockRect() image.Rectangle {
	d := b.activeDock()
	if d == nil {
		return image.Rectangle{}
	}
	h := b.clampDockHeight(d.height)
	return image.Rect(b.pageX(), b.h-int(math.Round(h*b.scale)), b.w-b.assistPageDevW(), b.h)
}

func (b *Browser) clampDockHeight(h float64) float64 {
	return min(max(h, 160), float64(b.h-b.ch)/b.scale-100)
}

func (b *Browser) dockBody() image.Rectangle {
	r := b.dockRect()
	if !r.Empty() {
		r.Min.Y += int(math.Round(dockBar * b.scale))
	}
	return r
}

func (b *Browser) openInspectDock(t *tab, id, ref string, generation uint64) {
	if d := t.dock; d != nil {
		b.focusInspectDock(dockAXDocument)
		d.page.SelectInspectedElement(id, t.page, generation, ref)
		return
	}
	u := inspectURL(id, ref)
	d := &inspectDock{url: u, height: max(260, float64(b.h-b.ch)*0.4/b.scale), scale: b.cfg.DPR}
	t.dock = d
	r := b.dockBody()
	d.page = engine.NewPage(engine.Config{
		Width: r.Dx(), Height: r.Dy(), DPR: d.scale, DisplayScale: d.scale, Fonts: b.fonts,
		Inspect: inspectHost{prof: b.inspectProfile(t)}, PrefersDark: b.pagesPreferDark(),
		Clipboard: b.pageClipboard(t), Primary: b.pagePrimary(t),
		OnContextMenu: func(m engine.ContextMenu) {
			t.post(func(b *Browser) {
				if b.activeDock() != d || !d.focus || t.dialog != nil || t.print != nil {
					return
				}
				// The pointer is already in window coordinates, as in openPageMenu.
				x, y := float64(b.mouseX)/b.scale, float64(b.mouseY)/b.scale
				b.openMenu(editMenuEntries(d.page, m), geom.RectXYWH(x, y-2, 0, 0), false, false)
			})
		},
		OnURL: func(u string) {
			if strings.HasPrefix(u, "about:inspect?") {
				t.post(func(b *Browser) { d.url = u })
			}
		},
		OnFrame: func(_ *image.RGBA, _ image.Rectangle) {
			t.post(func(b *Browser) {
				if b.activeDock() == d {
					b.pgRect = b.pgRect.Union(b.dockBody().Sub(b.pageOrigin()))
				}
			})
		},
		OnCursor: func(c platform.Cursor) {
			t.post(func(b *Browser) {
				if b.activeDock() == d {
					d.cursor = c
					b.updateCursor()
				}
			})
		},
		OnCaretRect: func(r image.Rectangle, ok bool) {
			t.post(func(b *Browser) {
				if b.activeDock() == d {
					d.caret, d.caretOK = r, ok
					if d.focus {
						b.updateTextInputRect()
					}
				}
			})
		},
		OnAccessibilityFocus: func() {
			t.postUser(func(b *Browser) {
				if b.activeDock() == d && t.dialog == nil && t.print == nil {
					b.focusInspectDock(dockAXDocument)
				}
			})
		},
	})
	b.resizePage()
	b.focusInspectDock(dockAXDocument)
	d.page.Navigate(u)
}

func (b *Browser) hideInspectDock(d *inspectDock) {
	d.drag, d.capture, d.inside, d.overBar = false, false, false, false
	if b.acc.ax != nil && b.acc.ax.dock == d {
		b.detachInspectAccessibility()
		b.dirtyCh = true
	}
	if !d.hidden {
		d.hidden = true
		d.page.SendInput(platform.MouseEvent{Kind: platform.MouseLeave})
		d.page.SetVisible(false)
	}
}

func (b *Browser) detachInspectDock(t *tab) {
	if d := t.dock; d != nil {
		t.dock = nil
		b.hideInspectDock(d)
		b.updateTextInputRect()
	}
}

func (b *Browser) closeInspectDock(t *tab) {
	if d := t.dock; d != nil {
		b.detachInspectDock(t)
		b.closePage(d.page, nil)
	}
}

func (b *Browser) resizeDock() {
	t := b.cur()
	if t == nil || t.dock == nil {
		return
	}
	d := t.dock
	r := b.dockBody()
	if r.Empty() || b.winHidden {
		b.hideInspectDock(d)
		return
	}
	if d.hidden {
		d.hidden = false
		d.page.SetVisible(true)
	}
	if d.scale != b.cfg.DPR {
		d.scale = b.cfg.DPR
		d.page.SetDisplayScale(d.scale)
		d.page.SetZoom(d.scale)
	}
	d.page.SendInput(platform.ResizeEvent{W: r.Dx(), H: r.Dy()})
}

func (b *Browser) paintInspectDock() {
	d := b.activeDock()
	if d == nil {
		return
	}
	r, body := b.dockRect(), b.dockBody()
	fill(b.buf, body, color.RGBA(colPageBg))
	d.page.ReadFrame(func(img *image.RGBA, _ image.Rectangle) {
		if img != nil {
			blit(b.buf.SubImage(body).(*image.RGBA), img, body.Min.X, body.Min.Y)
		}
	})
	p := b.painter(b.buf)
	x, y, w := float64(r.Min.X)/b.scale, float64(r.Min.Y)/b.scale, float64(r.Dx())/b.scale
	p.rect(geom.RectXYWH(x, y, w, dockBar), colToolbar)
	p.rect(geom.RectXYWH(x, y, w, 1), colBorder)
	p.round(geom.RectXYWH(x+w/2-22, y+11, 44, 3), 1.5, colIconOff)
	ink := colText
	if !b.canOpenInspectTab(b.cur()) {
		ink = colTextDim
	}
	p.text(i18n.T("inspect.open_tab", "Open in tab"), x+10, p.baseline(y, dockBar), 140, ink)
	p.cross(x+w-16, y+12, 5, 1.6, colIcon)
	if b.dockFocused() && d.part != dockAXDocument {
		r := b.inspectDockControls()[d.part-1]
		p.strokeRound(geom.RectXYWH(float64(r.Min.X)/b.scale, y, float64(r.Dx())/b.scale, dockBar).Inset(2, 2, 2, 2), 3, 1, colFocus)
	}
}

func (b *Browser) dockMouse(e platform.MouseEvent) bool {
	d := b.activeDock()
	if d == nil {
		return false
	}
	t := b.cur()
	r, body := b.dockRect(), b.dockBody()
	pt := image.Pt(e.X, e.Y)
	if d.drag {
		if e.Kind == platform.MouseUp || e.Kind == platform.MouseLeave {
			d.drag = false
		}
		if e.Kind == platform.MouseMove {
			d.height = float64(b.h-e.Y+d.offset) / b.scale
			b.resizePage()
		}
		b.updateCursor()
		return true
	}
	over := pt.In(r) && e.Kind != platform.MouseLeave && t.dialog == nil && t.print == nil && !b.tabOverlayOpen() && !b.tx.press.on && b.pressBtn != "page" && b.pressBtn != "addr"
	inside := over && pt.In(body)
	x, y := e.X-body.Min.X, e.Y-body.Min.Y
	if inside != d.inside {
		d.inside = inside
		kind := platform.MouseLeave
		if inside {
			kind = platform.MouseEnter
		}
		d.page.SendInput(platform.MouseEvent{X: x, Y: y, Kind: kind, Mods: e.Mods})
	}
	controls := b.inspectDockControls()
	open := pt.In(controls[dockAXOpen-1])
	closeBtn := pt.In(controls[dockAXClose-1])
	d.overBar = over && !inside && !open && !closeBtn
	if e.Kind == platform.MouseDown {
		if over {
			b.focusInspectDock(dockAXDocument)
		} else if d.focus {
			d.focus = false
			b.dirtyCh, b.dirtyPg = true, true
			b.updateTextInputRect()
		}
	}
	if !over && !d.capture {
		return false
	}
	if b.inPage {
		b.inPage = false
		t.page.SendInput(platform.MouseEvent{Kind: platform.MouseLeave, X: e.X - b.pageX(), Y: e.Y - b.ch})
	}
	b.updateCursor()
	if !inside && !d.capture {
		if e.Kind == platform.MouseDown && e.Button == platform.ButtonLeft {
			if open {
				if b.canOpenInspectTab(t) {
					b.openInspector(t, "")
				}
			} else if closeBtn {
				b.closeInspectDock(t)
				b.resizePage()
			} else {
				d.drag = true
				d.offset = e.Y - r.Min.Y
			}
		}
		return true
	}
	if e.Kind == platform.MouseDown {
		b.blurAddress()
		d.capture = true
	}
	if e.Kind == platform.MouseUp && e.Buttons == 0 || e.Kind == platform.MouseLeave {
		d.capture = false
	}
	e.X, e.Y = x, y
	d.page.SendInput(e)
	return true
}
