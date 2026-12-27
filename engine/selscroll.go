package engine

import (
	"math"
	"time"

	"browser/dom"
	"browser/internal/geom"
	"browser/layout"
)

// Autoscrolling of selection drags: while the button is held with the
// pointer past an edge of what is being selected in, that scrolls and the
// selection grows, also when the pointer rests.
//
//   - A selection in page content scrolls the innermost scroll container
//     of its anchor that the pointer is past and that can still move, else
//     the viewport. A selection in a textarea scrolls the textarea only.
//   - The pointer cannot leave a full-screen window, so a zone inside the
//     edges of the page's viewport counts as past them, once the pointer
//     has moved towards that edge since the press.
//   - Rendering steps drive it (selScrollStep); at the end of the scroll
//     range it stops asking for frames until the pointer moves again.

const (
	selScrollEdge  = 20.0   // width of the zone inside the viewport's edges, CSS px
	selScrollBase  = 80.0   // speed at the edge, CSS px/s
	selScrollGain  = 10.0   // more speed per CSS px past it
	selScrollMax   = 2400.0 // fastest, CSS px/s
	selScrollMaxDt = 100 * time.Millisecond
)

// selScrollState is the autoscroll of the selection drag in progress.
type selScrollState struct {
	on   bool
	node *dom.Node // what scrolls (nil: the viewport)
	x, y float64   // pointer at the last move, viewport CSS px
	at   time.Time // last step (zero: none yet)
}

// selDragHeld reports whether a selection drag is in progress.
func (in *inputState) selDragHeld() bool {
	return in.selecting && in.editNode != nil || in.selDragging && in.selAnchor.valid()
}

// selDragMove handles a pointer move of a selection drag: it extends the
// selection, and starts or stops autoscrolling.
func (ds *docState) selDragMove() {
	in := &ds.in
	s := &in.selScroll
	s.x, s.y = in.mx, in.my
	n, view, _, _, ok := ds.selScrollTarget(ds.layoutTree())
	if ok && !s.on {
		s.at = time.Time{}
	}
	s.on, s.node = ok, n
	ds.selDragExtend(view, ok)
}

// selDragExtend moves the end of the dragged selection to the pointer, or
// with clamp to the point of view (viewport coordinates) nearest to it:
// what scrolls is selected as far as it shows.
func (ds *docState) selDragExtend(view geom.Rect, clamp bool) {
	in := &ds.in
	if in.selecting && in.editNode != nil && !clamp {
		if g, ok := ds.fieldGeometry(in.editNode); ok && in.editNode.IsHTMLElement("textarea") {
			view, clamp = g.content.Translate(-ds.scrollX, -ds.scrollY), true
		}
	}
	mx, my := in.mx, in.my
	defer func() { in.mx, in.my = mx, my }()
	in.mx, in.my = in.selScroll.x, in.selScroll.y
	if clamp {
		in.mx = clampInside(in.mx, view.Min.X, view.Max.X)
		in.my = clampInside(in.my, view.Min.Y, view.Max.Y)
	}
	if in.selecting && in.editNode != nil {
		if idx, ok := ds.caretFromPoint(in.editNode); ok {
			in.caret = idx
			in.blinkStart = time.Now()
			ds.p.dirty = true
		}
		return
	}
	ds.selectionMouseMove()
}

// clampInside returns the point of [lo, hi) nearest to v, v itself if the
// range is empty.
func clampInside(v, lo, hi float64) float64 {
	if hi-lo < 2 {
		return v
	}
	return math.Max(lo+1, math.Min(v, hi-1))
}

// selScrollTarget returns what the selection drag scrolls with the pointer
// where it is (nil: the viewport), its visible part in viewport
// coordinates, and how far the pointer is past its edges on the axes it
// can move on. ok is false if nothing scrolls.
func (ds *docState) selScrollTarget(t *layout.Tree) (n *dom.Node, view geom.Rect, dx, dy float64, ok bool) {
	in := &ds.in
	if t == nil || !in.selDragHeld() || in.captureTarget != nil {
		return
	}
	x, y := in.selScroll.x, in.selScroll.y
	_, _, vw, vh := t.ScrollInfo(nil)
	if vw <= 0 || vh <= 0 {
		vp := ds.viewport()
		vw, vh = vp.W, vp.H
	}
	// past returns how far p is past [lo, hi), or in the edge zone of the
	// viewport's extent [0, size)
	past := func(p, lo, hi, press, size float64) float64 {
		edge := 0.0
		if ds.parent == nil {
			edge = math.Min(selScrollEdge, size/8)
		}
		switch {
		case p < lo:
			return p - lo
		case p >= hi:
			return p - hi + 1
		case p < edge && p < press-dragThreshold:
			return p - edge
		case p >= size-edge && p > press+dragThreshold:
			return p - (size - edge) + 1
		}
		return 0
	}
	can := func(d, pos, maxPos float64) float64 {
		if d > 0 && pos < maxPos-0.5 || d < 0 && pos > 0.5 {
			return d
		}
		return 0
	}
	field := in.selecting && in.editNode != nil
	c := in.selAnchor.node
	if field {
		c = in.editNode
		if !c.IsHTMLElement("textarea") {
			return
		}
	} else if c.Type != dom.ElementNode {
		c = c.Parent
	}
	for i := 0; c != nil && i < 1000; i++ {
		if c.Type == dom.ElementNode && t.IsScrollContainer(c) {
			cs := ds.res.Style(c)
			bb, bok := t.BorderBox(c)
			if cs != nil && bok {
				sw, sh, cw, ch := t.ScrollInfo(c)
				sx, sy := t.ScrollPosition(c)
				l := bb.Min.X + cs.BorderLeftWidth - ds.scrollX
				u := bb.Min.Y + cs.BorderTopWidth - ds.scrollY
				if field || scrollableStyle(cs.OverflowX) {
					dx = can(past(x, l, l+cw, in.pressX, vw), sx, sw-cw)
				}
				if field || scrollableStyle(cs.OverflowY) {
					dy = can(past(y, u, u+ch, in.pressY, vh), sy, sh-ch)
				}
				if dx != 0 || dy != 0 {
					view.Min.X, view.Min.Y = math.Max(l, 0), math.Max(u, 0)
					view.Max.X, view.Max.Y = math.Min(l+cw, vw), math.Min(u+ch, vh)
					return c, view, dx, dy, true
				}
			}
		}
		if field {
			return
		}
		if p := c.FlatTreeParent(); p != nil {
			c = p
		} else {
			c = c.ShadowIncludingParent()
		}
	}
	maxX, maxY := ds.viewportMaxScroll(t)
	ux, uy := ds.viewportUserScrollable(t)
	if ux {
		dx = can(past(x, 0, vw, in.pressX, vw), ds.scrollX, maxX)
	}
	if uy {
		dy = can(past(y, 0, vh, in.pressY, vh), ds.scrollY, maxY)
	}
	return nil, geom.RectXYWH(0, 0, vw, vh), dx, dy, dx != 0 || dy != 0
}

// selScrollStep scrolls for a selection drag held past an edge (called in
// each rendering step, before scroll events).
func (ds *docState) selScrollStep(now time.Time) {
	s := &ds.in.selScroll
	if !s.on {
		return
	}
	if ds.unloaded || ds.p.hidden || !ds.in.selDragHeld() {
		s.on = false
		return
	}
	if ds.renderBlocked() || ds.p.layoutHeld() {
		return
	}
	t := ds.layoutTree()
	n, view, dx, dy, ok := ds.selScrollTarget(t)
	if !ok {
		// the end of the scroll range: select up to the pointer
		s.on = false
		ds.selDragExtend(view, false)
		return
	}
	dt := frameInterval
	if !s.at.IsZero() {
		dt = max(0, min(now.Sub(s.at), selScrollMaxDt))
	}
	s.at, s.node = now, n
	dpr := ds.p.dpr
	if dpr <= 0 {
		dpr = 1
	}
	step := func(d float64) float64 {
		if d == 0 {
			return 0
		}
		v := math.Min(selScrollBase+selScrollGain*math.Abs(d), selScrollMax) * dt.Seconds()
		// whole device pixels, as the tile cache likes them
		return math.Copysign(math.Max(1, math.Round(v*dpr))/dpr, d)
	}
	ds.cancelRestoreScroll()
	ox, oy := t.ScrollPosition(n)
	if n == nil {
		ds.scrollTo(ox+step(dx), oy+step(dy))
	} else {
		ds.setElementScroll(n, ox+step(dx), oy+step(dy))
	}
	if nx, ny := t.ScrollPosition(n); nx == ox && ny == oy {
		s.on = false
		return
	}
	ds.noteUserScroll(n) // touchind.go
	ds.selDragExtend(view, true)
}
