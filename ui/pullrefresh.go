package ui

import (
	"math"
	"time"

	"browser/internal/geom"
	"browser/platform"
)

const pullThreshold = 64 // dp of finger travel

type pullGesture struct {
	possible, decided, active, ended bool
	startY                           float64
	last                             int64
	fast                             bool
}

// Lock the axis before consent: pending deltas may later be coalesced.
func (g *pullGesture) direction(dx, dy float64) {
	if !g.decided {
		g.decided = true
		g.possible = g.possible && -dy > math.Abs(dx)
	}
}

type pullIndicator struct {
	t                          *tab
	distance                   float64
	armed, spinning, returning bool
	since                      time.Time
	interval                   time.Duration
	timer                      *time.Timer
}

// A second finger can synthesize a pan end before pinch start.
func (b *Browser) checkPullContacts(s *touchSeq, e platform.TouchEvent) {
	if len(e.Points) > 1 || e.Phase == platform.TouchCancel {
		s.pull.possible = false
		b.cancelPull(s)
	}
}

func (b *Browser) pullEnabled(t *tab) bool {
	return b.phoneLayout() && !b.set.last.NoPullRefresh && !b.fullscreen && b.chromeShown() &&
		t == b.cur() && t != nil && !t.loading && b.tselPageFree() && b.tch.ov.sheet == nil && !b.readerState().Active && !b.tch.pull.spinning
}

func (b *Browser) pullMove(s *touchSeq, x, y float64) bool {
	g := &s.pull
	if !g.possible || !g.decided {
		return false
	}
	if g.active && b.tch.pull.t != s.t || !b.pullEnabled(s.t) || s.startRes == nil || !s.startRes.PullRefresh || s.moveRes == nil || s.moveRes.Dropped || s.firstRes != nil && s.firstRes.Dropped {
		g.possible = false
		b.cancelPull(s)
		return false
	}
	d := (y - g.startY) / b.scale
	if !(d > 0) || math.IsInf(d, 0) {
		// Hand the part above the original contact back to normal scrolling.
		if g.active {
			b.cancelPull(s)
			if d < 0 && !math.IsInf(d, 0) {
				s.t.page.TouchScroll(int(x)-s.origin.X, int(y)-s.origin.Y, 0, -d*b.scale)
			}
			return true
		}
		g.possible = false
		return false
	}
	d = math.Min(d, 1024)
	if !g.active {
		b.clearPull()
		g.active = true
		b.tch.pull = pullIndicator{t: s.t, interval: time.Second / 60}
	}
	r := &b.tch.pull
	if g.fast {
		r.interval = time.Second / 120
	}
	if d >= pullThreshold && !r.armed {
		b.hapticLongPress()
	}
	r.distance, r.armed = d, d >= pullThreshold
	b.touchOverlayChanged()
	return true
}

func (b *Browser) finishPull(s *touchSeq, y float64) bool {
	if !s.pull.active {
		return false
	}
	r := &b.tch.pull
	travel := (y - s.pull.startY) / b.scale
	if r.t != s.t || !b.pullEnabled(s.t) || !(travel >= pullThreshold) || math.IsInf(travel, 0) {
		b.cancelPull(s)
		return true
	}
	s.pull.active, s.pull.possible = false, false
	r.spinning, r.armed, r.since = true, true, time.Now()
	r.distance = pullThreshold
	b.animatePull()
	b.userAction(s.t).Reload()
	return true
}

func (b *Browser) cancelPull(s *touchSeq) {
	if !s.pull.active {
		return
	}
	s.pull.active, s.pull.possible = false, false
	r := &b.tch.pull
	if r.t != s.t {
		return
	}
	r.returning, r.armed, r.since = true, false, time.Now()
	b.animatePull()
}

func (b *Browser) clearPull() {
	r := &b.tch.pull
	if r.t == nil {
		return
	}
	if r.timer != nil {
		r.timer.Stop()
	}
	*r = pullIndicator{}
	b.touchOverlayChanged()
}

// One outstanding wakeup. Compute motion from elapsed time so a delayed
// frame cannot slow the spinner or prolong the return.
func (b *Browser) animatePull() {
	r := &b.tch.pull
	age := time.Since(r.since)
	reduced := b.a11yp.media.ReducedMotion
	if r.t == nil || r.t != b.cur() || r.returning && (reduced || age >= 160*time.Millisecond) ||
		r.spinning && !r.t.loading && age >= time.Second {
		b.clearPull()
		return
	}
	b.touchOverlayChanged()
	delay := r.interval
	if reduced {
		delay = time.Second
	}
	since := r.since
	r.timer = time.AfterFunc(delay, func() {
		b.postUser(func() {
			if r.since == since {
				b.animatePull()
			}
		})
	})
}

func (b *Browser) pullRect() geom.Rect {
	r := &b.tch.pull
	if r.t == nil || r.t != b.cur() || !b.phoneLayout() || b.fullscreen || b.scale <= 0 || b.w <= 0 {
		return geom.Rect{}
	}
	return geom.RectXYWH(float64(b.w)/b.scale/2-24, float64(b.ch)/b.scale, 48, 90)
}

func (b *Browser) paintPull(p *painter) {
	area := b.pullRect()
	if area.Empty() {
		return
	}
	r := &b.tch.pull
	fraction := r.distance / pullThreshold
	// Ease into a bounded extension even for very long pulls.
	travel := 86 * fraction / (fraction + 0.65)
	angle := math.Min(fraction, 1) * 2 * math.Pi
	if b.a11yp.media.ReducedMotion {
		travel, angle = 52, 0
	} else if r.returning {
		travel *= math.Pow(math.Max(0, 1-time.Since(r.since).Seconds()/0.16), 2)
	} else if r.spinning {
		angle = time.Since(r.since).Seconds() * 2 * math.Pi / 0.8
	}
	p.c.Save()
	defer p.c.Restore()
	p.c.ClipRect(area)
	p.c.Translate(area.Min.X+24, area.Min.Y-21+travel)
	disc := geom.RectXYWH(-19, -19, 38, 38)
	p.round(geom.RectXYWH(-20, -19, 40, 40), 20, colShadow)
	bg, fg := colPopup, colFocus
	if r.armed {
		bg, fg = fg, bg
	}
	p.round(disc, 19, bg)
	p.c.Rotate(angle)
	p.c.Scale(1.45, 1.45)
	p.reloadIcon(0, 0, fg)
}
