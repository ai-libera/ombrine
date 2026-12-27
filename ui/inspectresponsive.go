package ui

import (
	"time"

	"browser/platform"
)

// A desktop preview starts at the usual page origin. Its surrounding
// area belongs to the browser and must not send clicks to document.body.
func (t *tab) outsidePreview(x, y int) bool {
	if t.page == nil {
		return false
	}
	w, h, _ := t.page.ResponsivePreview()
	return w != 0 && (x < 0 || y < 0 || x >= w || y >= h)
}

// Feed mouse presses through the same gesture recognizer and touch-action
// checks as a single finger. Hold the sequence until release or cancellation.
func (b *Browser) previewMouse(e platform.MouseEvent) bool {
	t := b.cur()
	phase := platform.TouchStart
	changed := 0
	if b.tch.preview {
		switch e.Kind {
		case platform.MouseUp:
			phase = platform.TouchEnd
		case platform.MouseMove:
			phase, changed = platform.TouchMove, -1
		case platform.MouseLeave:
			phase, changed = platform.TouchCancel, -1
		default:
			return true
		}
		if t == nil || b.tch.seq == nil || t != b.tch.seq.t {
			phase, changed = platform.TouchCancel, -1
		} else if _, _, touch := t.page.ResponsivePreview(); !touch {
			phase, changed = platform.TouchCancel, -1
		}
		if phase != platform.TouchMove {
			b.tch.preview = false
		}
	} else {
		if t == nil || b.tch.on || b.tch.seq != nil {
			return false
		}
		if _, _, touch := t.page.ResponsivePreview(); !touch {
			return false
		}
		if e.Kind == platform.MouseMove || e.Kind == platform.MouseEnter {
			return true
		}
		if e.Kind != platform.MouseDown || e.Button != platform.ButtonLeft || b.touchPageAt(float64(e.X), float64(e.Y)) != t {
			return false
		}
		b.tch.preview = true
	}
	b.handleTouch(platform.TouchEvent{
		Phase: phase, Changed: changed, Mods: e.Mods, Time: time.Now().UnixMilli(),
		Points: []platform.TouchPoint{{X: float64(e.X), Y: float64(e.Y), Pressure: 1, Radius: 5 * b.scale}},
	})
	return true
}
