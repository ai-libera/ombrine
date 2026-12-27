package ui

import (
	"math"

	"browser/platform"
)

// Touch gesture recognition (touch.go feeds it raw platform.TouchEvents
// once the window delivers them, platform.TouchEventer). Pure logic on
// window device pixels and the events' millisecond timestamps, so it
// can be tested without a window:
//
//   - tap: one finger down and up without moving past the slop and
//     before the long-press delay;
//   - long press: one finger held still for longPressMS (Tick);
//   - pan: one finger moving past the slop, then its deltas; at the
//     end its release velocity (least squares over the last
//     velocityWindowMS), for a fling;
//   - pinch: two fingers; the change of their distance (scale factor
//     since the previous step) and their midpoint. When one of them
//     lifts, the other one pans on from where it is.

const (
	touchSlopDP      = 8   // movement before a touch becomes a pan
	longPressMS      = 450 // Android's long-press timeout (400-500 ms)
	velocityWindowMS = 100
	maxFlingDP       = 8000.0 // dp/s (Android ViewConfiguration)
	maxGestureSample = 64
	railBreakMult    = 3.0 // perpendicular drift (in slops) that unlocks an axis rail
)

const (
	railNone uint8 = iota
	railY          // locked to vertical scrolling (DX=0, VX=0)
	railX          // locked to horizontal scrolling (DY=0, VY=0)
)

type gestureKind uint8

const (
	gTap gestureKind = iota + 1
	gLongPress
	gPanStart // X, Y is the start point; DX, DY identify the initial direction
	gPan      // DX, DY: content scroll delta (finger moved up: DY > 0)
	gPanEnd   // VX, VY: release velocity of the content, px/s (0 when it stopped)
	gPinchStart
	gPinch // Scale: factor since the previous gPinch/gPinchStart; X, Y the midpoint
	gPinchEnd
	gCancel
)

// gesture is one recognised step.
type gesture struct {
	Kind           gestureKind
	X, Y           float64 // window device px
	DX, DY, VX, VY float64
	Scale          float64
}

type gsample struct {
	t    int64
	x, y float64
}

// gestureRec recognises the gestures of one touch screen.
type gestureRec struct {
	slop float64 // device px

	down      bool
	id        int // the panning (or only) finger
	x0, y0    float64
	t0        int64
	lx, ly    float64
	panning   bool
	rail      uint8 // scroll-axis rail lock (railNone / railY / railX)
	consumed  bool  // long press or pinch: no tap at the end
	pinching  bool
	pinchID   int // the second finger
	pinchDist float64
	samples   []gsample
	fingers   int
}

func newGestureRec(slop float64) *gestureRec {
	if !(slop > 0) || slop > 1000 {
		slop = touchSlopDP
	}
	return &gestureRec{slop: slop}
}

func findPoint(ps []platform.TouchPoint, id int) (platform.TouchPoint, bool) {
	for _, p := range ps {
		if p.ID == id {
			return p, true
		}
	}
	return platform.TouchPoint{}, false
}

// Feed processes one touch event and returns the gestures it completes.
func (g *gestureRec) Feed(e platform.TouchEvent) []gesture {
	var out []gesture
	g.fingers = len(e.Points)
	switch e.Phase {
	case platform.TouchStart:
		if e.Changed < 0 || e.Changed >= len(e.Points) {
			return nil
		}
		p := e.Points[e.Changed]
		if !g.down {
			*g = gestureRec{slop: g.slop, samples: g.samples[:0], fingers: len(e.Points)}
			g.down, g.id = true, p.ID
			g.x0, g.y0, g.lx, g.ly, g.t0 = p.X, p.Y, p.X, p.Y, e.Time
			g.addSample(e.Time, p.X, p.Y)
			return nil
		}
		if g.pinching || p.ID == g.id {
			return nil // a third finger: ignored
		}
		a, ok := findPoint(e.Points, g.id)
		if !ok {
			return nil
		}
		if g.panning {
			out = append(out, gesture{Kind: gPanEnd, X: a.X, Y: a.Y})
			g.panning = false
		}
		g.rail = railNone
		g.pinching, g.consumed, g.pinchID = true, true, p.ID
		g.pinchDist = math.Hypot(a.X-p.X, a.Y-p.Y)
		out = append(out, gesture{Kind: gPinchStart, X: (a.X + p.X) / 2, Y: (a.Y + p.Y) / 2, Scale: 1})
	case platform.TouchMove:
		if !g.down {
			return nil
		}
		a, ok := findPoint(e.Points, g.id)
		if !ok {
			return nil
		}
		if g.pinching {
			b, ok := findPoint(e.Points, g.pinchID)
			if !ok {
				return nil
			}
			d := math.Hypot(a.X-b.X, a.Y-b.Y)
			if d < 1 || g.pinchDist < 1 {
				return nil
			}
			s := d / g.pinchDist
			if math.Abs(s-1) < 1e-3 {
				return nil
			}
			g.pinchDist = d
			return append(out, gesture{Kind: gPinch, X: (a.X + b.X) / 2, Y: (a.Y + b.Y) / 2, Scale: s})
		}
		g.addSample(e.Time, a.X, a.Y)
		if !g.panning && !g.consumed && (math.Abs(a.X-g.x0) > g.slop || math.Abs(a.Y-g.y0) > g.slop) {
			g.panning = true
			g.lx, g.ly = g.x0, g.y0
			adx, ady := math.Abs(a.X-g.x0), math.Abs(a.Y-g.y0)
			switch {
			case ady >= 2*adx:
				g.rail = railY
			case adx >= 2*ady:
				g.rail = railX
			default:
				g.rail = railNone
			}
			out = append(out, gesture{Kind: gPanStart, X: g.x0, Y: g.y0, DX: g.x0 - a.X, DY: g.y0 - a.Y})
		}
		if g.panning {
			// Unlock the axis rail if the user deliberately drags far along
			// the perpendicular axis (e.g. panning around a zoomed-in map).
			if g.rail == railY && math.Abs(a.X-g.x0) > railBreakMult*g.slop {
				g.rail = railNone
			} else if g.rail == railX && math.Abs(a.Y-g.y0) > railBreakMult*g.slop {
				g.rail = railNone
			}
			dx, dy := g.lx-a.X, g.ly-a.Y
			g.lx, g.ly = a.X, a.Y
			if g.rail == railY {
				dx = 0
			} else if g.rail == railX {
				dy = 0
			}
			if dx != 0 || dy != 0 {
				out = append(out, gesture{Kind: gPan, X: a.X, Y: a.Y, DX: dx, DY: dy})
			}
		}
	case platform.TouchEnd:
		if !g.down || e.Changed < 0 || e.Changed >= len(e.Points) {
			return nil
		}
		p := e.Points[e.Changed]
		if g.pinching {
			if p.ID != g.id && p.ID != g.pinchID {
				return nil
			}
			g.pinching = false
			out = append(out, gesture{Kind: gPinchEnd})
			left := g.pinchID
			if p.ID == g.pinchID {
				left = g.id
			}
			if q, ok := findPoint(e.Points, left); ok && len(e.Points) > 1 {
				// the other finger pans on from where it is
				g.id = q.ID
				g.rail = railNone
				g.x0, g.y0 = q.X, q.Y
				g.lx, g.ly = q.X, q.Y
				g.samples = append(g.samples[:0], gsample{e.Time, q.X, q.Y})
				g.panning = true
				out = append(out, gesture{Kind: gPanStart, X: q.X, Y: q.Y})
			} else {
				g.down = false
			}
			return out
		}
		if p.ID != g.id {
			return nil
		}
		g.down = false
		switch {
		case g.panning:
			g.addSample(e.Time, p.X, p.Y)
			vx, vy := g.velocity()
			if g.rail == railY {
				vx = 0
			} else if g.rail == railX {
				vy = 0
			}
			out = append(out, gesture{Kind: gPanEnd, X: p.X, Y: p.Y, VX: -vx, VY: -vy})
		case !g.consumed && e.Time-g.t0 < longPressMS:
			out = append(out, gesture{Kind: gTap, X: g.x0, Y: g.y0})
		case !g.consumed:
			// held past the delay without a Tick: still a long press
			out = append(out, gesture{Kind: gLongPress, X: g.x0, Y: g.y0})
		}
	case platform.TouchCancel:
		if g.down {
			g.down, g.panning, g.pinching = false, false, false
			out = append(out, gesture{Kind: gCancel})
		}
	}
	return out
}

// Tick reports a long press once the finger has been held still for
// longPressMS (now: the touch events' clock).
func (g *gestureRec) Tick(now int64) []gesture {
	if !g.down || g.panning || g.pinching || g.consumed || now-g.t0 < longPressMS {
		return nil
	}
	g.consumed = true
	return []gesture{{Kind: gLongPress, X: g.x0, Y: g.y0}}
}

// Active reports whether a finger is down.
func (g *gestureRec) Active() bool { return g.down }

func (g *gestureRec) addSample(t int64, x, y float64) {
	if len(g.samples) >= maxGestureSample {
		n := copy(g.samples, g.samples[len(g.samples)-maxGestureSample/2:])
		g.samples = g.samples[:n]
	}
	g.samples = append(g.samples, gsample{t, x, y})
}

// velocity is the finger's velocity (px/s) at its last sample: the
// least-squares slope of the samples of the last velocityWindowMS, 0
// when there are not enough (the finger stopped before lifting).
func (g *gestureRec) velocity() (vx, vy float64) {
	s := g.samples
	if len(s) < 2 {
		return 0, 0
	}
	last := s[len(s)-1].t
	i := len(s) - 1
	for i > 0 && last-s[i-1].t <= velocityWindowMS {
		i--
	}
	s = s[i:]
	if len(s) < 2 || s[len(s)-1].t-s[0].t < 5 {
		return 0, 0
	}
	var st, sx, sy, stt, stx, sty float64
	for _, p := range s {
		t := float64(p.t-last) / 1000
		st += t
		sx += p.x
		sy += p.y
		stt += t * t
		stx += t * p.x
		sty += t * p.y
	}
	n := float64(len(s))
	den := n*stt - st*st
	if den <= 0 {
		return 0, 0
	}
	vx = (n*stx - st*sx) / den
	vy = (n*sty - st*sy) / den
	if math.IsNaN(vx) || math.IsNaN(vy) {
		return 0, 0
	}
	return vx, vy
}

// flingStep advances a fling with exponential velocity decay (time
// constant flingTau) by dt seconds: it returns the distance covered and
// the new velocity.
func flingStep(v, dt float64) (dist, nv float64) {
	decay := math.Exp(-dt / flingTau)
	return v * flingTau * (1 - decay), v * decay
}

const (
	flingMinDP   = 250.0 // dp/s: slower releases do not fling
	flingStopDP  = 20.0  // dp/s
	flingTau     = 0.33  // s (as the backend's fallback)
	flingFrameMS = 16
	flingMaxMS   = 4000
)
