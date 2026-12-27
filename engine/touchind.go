package engine

import (
	"image"
	"math"
	"sync"

	"browser/dom"
)

// Overlay scroll indicators (Config.OnScrollIndicator, touch screens).
//
// Phones have overlay scrollbars: thin thumbs that take no layout space,
// appear while something scrolls and fade out after. In a mobile
// viewport layout reserves no scrollbar gutters and paints no element
// scrollbars (layout.Viewport.OverlayScrollbars, doc.go), and after each
// rendering step the engine reports the scroller that last moved
// (Config.OnScrollIndicator): its visible rectangle in page-viewport
// device px and where its thumbs are, as fractions of its length. The
// ui draws the thumbs over the page and fades them. The scrollers are
// the top-level viewport (whatever scrolled it: a drag, a fling, the
// compositor, script) and the element, or frame viewport, the user last
// scrolled (scrollBy: drags, the wheel, keys).

// ScrollIndicator is where the overlay scrollbars of a scroller are.
type ScrollIndicator struct {
	// Rect is the scroller's visible area, device px of the page viewport.
	Rect image.Rectangle
	// V and H are the vertical and horizontal thumbs' start and end as
	// fractions of Rect's height and width; {0, 0}: no bar on that axis.
	V, H [2]float64
}

// scrollIndState is Page.tch.ind.
type scrollIndState struct {
	ds         *docState // the document of the scroller the user last scrolled
	node       *dom.Node // that scroller (nil: ds's viewport)
	pending    bool      // it scrolled since the last report
	top        *docState // the top-level document the last scroll offsets are of
	topX, topY float64
	mu         sync.Mutex // guards last (shared with compositor goroutine)
	last       ScrollIndicator
}

// sameIndicator reports whether a and b place the overlay thumbs at the same
// position within a tiny sub-pixel tolerance (1e-5 of track length), so 1-ULP
// float64 differences between compositor and loop scroll offsets do not emit
// duplicate indicator updates.
func sameIndicator(a, b ScrollIndicator) bool {
	if a.Rect != b.Rect {
		return false
	}
	if (a.V[1] > a.V[0]) != (b.V[1] > b.V[0]) || (a.H[1] > a.H[0]) != (b.H[1] > b.H[0]) {
		return false
	}
	const eps = 1e-5
	return math.Abs(a.V[0]-b.V[0]) < eps && math.Abs(a.V[1]-b.V[1]) < eps &&
		math.Abs(a.H[0]-b.H[0]) < eps && math.Abs(a.H[1]-b.H[1]) < eps
}

// emitScrollIndicator delivers ind to OnScrollIndicator if it differs from
// the last reported indicator. Safe from both the loop and compositor
// goroutines so compositor scrolls update the thumb in the same UI render
// pass as the frame instead of triggering a second Present later.
func (p *Page) emitScrollIndicator(ind ScrollIndicator) {
	cb := p.cfg.OnScrollIndicator
	if cb == nil {
		return
	}
	st := &p.tch.ind
	st.mu.Lock()
	if sameIndicator(ind, st.last) {
		st.mu.Unlock()
		return
	}
	st.last = ind
	st.mu.Unlock()
	cb(ind)
}

func scrollThumb(client, total, pos float64) [2]float64 {
	if !(total > client+0.5) || !(client > 0) || math.IsInf(total, 0) {
		return [2]float64{}
	}
	a := math.Max(0, math.Min(1, pos/total))
	b := math.Max(a, math.Min(1, (pos+client)/total))
	return [2]float64{a, b}
}

// noteUserScroll records that the user scrolled n (nil: ds's viewport).
func (ds *docState) noteUserScroll(n *dom.Node) {
	if ds.p.cfg.OnScrollIndicator == nil {
		return
	}
	st := &ds.p.tch.ind
	st.ds, st.node, st.pending = ds, n, true
}

// reportScrollIndicator reports the overlay scrollbars of what scrolled
// since the last rendering step.
func (p *Page) reportScrollIndicator() {
	cb := p.cfg.OnScrollIndicator
	if cb == nil || p.hidden {
		return
	}
	st := &p.tch.ind
	top := p.cur
	if top == nil || top.unloaded {
		return
	}
	if st.top != top {
		// a new document: its first scroll position is not a scroll
		st.top, st.topX, st.topY = top, top.scrollX, top.scrollY
	} else {
		dpr := p.dpr
		if !(dpr > 0) {
			dpr = 1
		}
		if math.Abs(top.scrollX-st.topX)*dpr >= 0.5 || math.Abs(top.scrollY-st.topY)*dpr >= 0.5 {
			st.topX, st.topY = top.scrollX, top.scrollY
			if !st.pending {
				st.ds, st.node, st.pending = top, nil, true
			}
		}
	}
	if !st.pending {
		return
	}
	st.pending = false
	ds := st.ds
	if ds == nil || !ds.current() {
		return
	}
	ind, ok := p.scrollIndicatorOf(ds, st.node)
	if !ok {
		return
	}
	p.emitScrollIndicator(ind)
}

// scrollIndicatorOf computes the overlay scrollbars of scroller n of ds
// (nil: its viewport).
func (p *Page) scrollIndicatorOf(ds *docState, n *dom.Node) (ScrollIndicator, bool) {
	var ind ScrollIndicator
	t := ds.layoutTree()
	if t == nil {
		return ind, false
	}
	dpr := p.dpr
	if !(dpr > 0) {
		dpr = 1
	}
	vvx := 0
	if p.vv.on {
		p.vv.mu.Lock()
		vvx = p.vv.ox
		p.vv.mu.Unlock()
	}
	dev := func(v float64) int { return int(math.Max(-1e7, math.Min(1e7, v))) }
	if n == nil && ds.parent == nil {
		// the top-level viewport: the page area; horizontally the visual
		// viewport inside the (possibly zoomed) frame
		w, h := p.devW, p.devH
		if p.vv.on {
			p.vv.mu.Lock()
			w = p.vv.winW
			p.vv.mu.Unlock()
		}
		docW, docH := t.DocumentSize()
		vp := ds.viewport()
		ind.Rect = image.Rect(0, 0, w, h)
		ind.V = scrollThumb(vp.H, docH, ds.scrollY)
		ind.H = scrollThumb(float64(w), docW*dpr, ds.scrollX*dpr+float64(vvx))
		return ind, ind.V != [2]float64{} || ind.H != [2]float64{}
	}
	ox, oy, ok := ds.topOffset()
	if !ok {
		return ind, false
	}
	var x0, y0, x1, y1 float64 // ds document coordinates
	if n == nil {
		vp := ds.viewport()
		docW, docH := t.DocumentSize()
		x0, y0, x1, y1 = ds.scrollX, ds.scrollY, ds.scrollX+vp.W, ds.scrollY+vp.H
		ind.V = scrollThumb(vp.H, docH, ds.scrollY)
		ind.H = scrollThumb(vp.W, docW, ds.scrollX)
	} else {
		if !n.IsConnected() || n.OwnerDocument != ds.doc {
			return ind, false
		}
		bb, ok := t.BorderBox(n)
		cs := ds.res.Style(n)
		if !ok || cs == nil || !finiteRectE(bb) {
			return ind, false
		}
		sw, sh, cw, ch := t.ScrollInfo(n)
		sx, sy := t.ScrollPosition(n)
		x0, y0 = bb.Min.X+cs.BorderLeftWidth, bb.Min.Y+cs.BorderTopWidth
		x1, y1 = x0+cw, y0+ch
		ind.V = scrollThumb(ch, sh, sy)
		ind.H = scrollThumb(cw, sw, sx)
	}
	ind.Rect = image.Rect(dev((x0+ox)*dpr)-vvx, dev((y0+oy)*dpr), dev((x1+ox)*dpr)-vvx, dev((y1+oy)*dpr))
	if ind.Rect.Empty() {
		return ind, false
	}
	return ind, ind.V != [2]float64{} || ind.H != [2]float64{}
}
