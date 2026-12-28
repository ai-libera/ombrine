package ui

import (
	"browser/gfx"
	"browser/internal/geom"
)

// Reserve three measured lines independent of site text so
// layout, hit testing and painting agree before the first frame.
const (
	infoLineH    = 20.0
	infoMessageH = 3*infoLineH + 8
	infoActionsH = 44.0
)

func (b *Browser) stackInfoBar() bool {
	return b.uiFontSize() > phFontSize || b.uiW() < 760 || b.phoneLayout() && b.uiW() < 900
}

func (b *Browser) infoBarRect(y float64, note bool) geom.Rect {
	h := jsBarH
	if b.stackInfoBar() {
		h = b.painter(nil).messageHeight()
		if !note {
			h += infoActionsH
		}
	}
	return geom.RectXYWH(0, y, b.uiW(), h)
}

func (p *painter) messageHeight() float64 { return 3*p.lineHeight(infoLineH) + 8 }

// Close stays beside the message. Actions get the full width below it.
func infoBarRows(r geom.Rect) (msg, actions, closeR geom.Rect) {
	msg, actions = r, r
	if r.H() > jsBarH {
		msg.Max.Y = max(msg.Min.Y+infoMessageH, r.Max.Y-infoActionsH)
		actions.Min.Y = msg.Max.Y
	}
	closeR = geom.RectXYWH(r.Max.X-8-jsBarCloseW, msg.Min.Y+(msg.H()-jsBarCloseW)/2, jsBarCloseW, jsBarCloseW)
	msg.Min.X += 38
	msg.Max.X = closeR.Min.X - 10
	actions.Min.X += 8
	actions.Max.X = r.Max.X - 8
	if r.H() == jsBarH {
		actions.Max.X = msg.Max.X
	}
	return
}

// Prefer a complete shorter question over a truncated longer one.
func infoBarLines(p *painter, r geom.Rect, forms []string) []string {
	if r.W() <= 0 || len(forms) == 0 {
		return nil
	}
	for i, s := range forms {
		s = clipRunes(s, 512)
		if r.H() <= jsBarH {
			if p.measure(s) <= r.W() || i == len(forms)-1 {
				return []string{s}
			}
			continue
		}
		limit := max(1, int(r.H()/p.lineHeight(infoLineH)))
		lines := wrapLines(p, s, r.W(), limit+1)
		if len(lines) <= limit {
			return lines
		}
		if i == len(forms)-1 {
			return wrapLines(p, s, r.W(), limit)
		}
	}
	return nil
}

func paintInfoMessage(p *painter, r geom.Rect, forms []string) {
	lines := infoBarLines(p, r, forms)
	y := r.Min.Y + (r.H()-float64(len(lines))*p.lineHeight(infoLineH))/2
	for _, s := range lines {
		p.text(s, r.Min.X, p.baseline(y, p.lineHeight(infoLineH)), r.W(), colText)
		y += p.lineHeight(infoLineH)
	}
}

func infoBarButtons(p *painter, row geom.Rect, left, right string) (first, second geom.Rect) {
	h := min(row.H(), max(row.H()-10, p.lineHeight(0)+4))
	y := row.Min.Y + (row.H()-h)/2
	x := row.Max.X
	pad := sessionBtnPad
	lw, rw := p.measure(left), p.measure(right)
	if right != "" {
		if lw+rw+4*pad+8 > row.W() {
			pad = 6
		}
		space := max(0, row.W()-lw-2*pad-8)
		if p.size > phFontSize {
			space = max(space, (row.W()-8)/2)
		}
		w := min(rw+2*pad, space)
		second = geom.RectXYWH(x-w, y, w, h)
		x = second.Min.X - 8
	}
	w := min(lw+2*pad, max(0, x-row.Min.X))
	first = geom.RectXYWH(x-w, y, w, h)
	return
}

func paintInfoLabel(p *painter, r geom.Rect, label string, col gfx.Paint) {
	if r.Empty() {
		return
	}
	if r.W() <= 8 {
		return
	}
	x := r.Min.X + max(4, (r.W()-p.measure(label))/2)
	p.text(label, x, p.baseline(r.Min.Y, r.H()), r.W()-8, col)
}

// Allow extra lines when even the shortest message no longer fits.
// Keep the site-controlled part bounded just as in infoBarLines.
func (b *Browser) fitBarText(r geom.Rect, forms []string) geom.Rect {
	if len(forms) == 0 || b.uiFontSize() <= phFontSize {
		return r
	}
	msg, _, _ := infoBarRows(r)
	p := b.painter(nil)
	lines := wrapLines(p, clipRunes(forms[len(forms)-1], 512), msg.W(), 8)
	if len(lines) > 3 {
		r.Max.Y += float64(len(lines)-3) * p.lineHeight(infoLineH)
	}
	return r
}

// Scroll stacked bars together when the keyboard leaves little space.
func (b *Browser) scrollBarRect(r geom.Rect, translation bool) geom.Rect {
	if b.barScroll <= 0 {
		return r
	}
	bottom := r.Max.Y
	if translation {
		bottom += b.xlBarBox(0).H()
	}
	b.barScroll = min(b.barScroll, max(0, bottom-b.uiH()))
	return r.Translate(0, -b.barScroll)
}
