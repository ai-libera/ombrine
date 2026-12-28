package ui

import (
	"math"

	"browser/internal/geom"
	"browser/platform"
)

// A touch drag reaches chrome as pixel wheel events. Move the layout
// itself so that the painted controls and their hit targets stay together.
func (b *Browser) panelWheel(e platform.WheelEvent) bool {
	step := e.DY / b.scale
	if e.DeltaMode == platform.DeltaLine {
		step = e.DY * popItemH
	}
	if math.IsNaN(step) || math.IsInf(step, 0) {
		return false
	}
	pt := b.devPt(e.X, e.Y)
	if t := b.cur(); t != nil && t.dialog != nil {
		d := t.dialog
		d.scroll += step
		p := b.painter(nil)
		switch {
		case d.auth != nil:
			b.authLayout(p, d)
		case d.pk != nil:
			b.pkLayout(p, d)
		default:
			b.dialogLayout(p, d)
		}
		b.dirtyPg = true
		b.fxDirty()
		return true
	}
	if bb := b.perm.bubble; bb != nil && bb.rect.Contains(pt) {
		bb.scroll += step
		b.permLayout()
		b.fxDirty()
		return true
	}
	if bb := b.pw.bubble; bb != nil && bb.rect.Contains(pt) {
		bb.scroll += step
		b.pwLayout()
		b.fxDirty()
		return true
	}
	if e.Y >= b.ch && b.uiFontSize() > phFontSize {
		r, ok := b.xlBarRect()
		if !ok {
			r, ok = b.jsBarRect()
		}
		if !ok {
			r, ok = b.gpuBarRect()
		}
		if ok && pt.Y < r.Max.Y {
			b.barScroll = clampF(b.barScroll+step, 0, max(0, r.Max.Y+b.barScroll-b.uiH()))
			b.fxDirty()
			return true
		}
	}
	return false
}

// The first rectangle is the whole panel. Clamp again after resizing
// or a font change, and leave absent controls empty.
func (d *dialogState) scrollLayout(height float64, box *geom.Rect, controls ...*geom.Rect) {
	d.scroll = clampF(d.scroll, 0, max(0, box.Max.Y+8-height))
	if d.scroll == 0 {
		return
	}
	*box = box.Translate(0, -d.scroll)
	for _, r := range controls {
		if !r.Empty() {
			*r = r.Translate(0, -d.scroll)
		}
	}
}
