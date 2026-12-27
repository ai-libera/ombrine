package engine

import (
	"image"
	"math/rand"
	"sync"
	"testing"
	"time"
)

// TestTouchScrollWithHorizontalDriftUsesCompositor verifies that realistic
// finger drags/flings with small horizontal drift (dx != 0) still take the
// compositor fast path when the page has no horizontal scroll and the finger
// is not over a horizontal scroll container, instead of falling back to the
// event loop and invalidating the commit.
func TestTouchScrollWithHorizontalDriftUsesCompositor(t *testing.T) {
	t.Parallel()
	fl := &frameLog{}
	tp := newCompPage(t, stripesPage("", ""), fl, func(c *Config) {
		c.DPR = 2.625
		c.Width, c.Height = 1080, 2133
		c.MobileViewport = true
		c.MaxTouchPoints = 5
	})
	var s0 ScrollStats
	tp.do(func(d *Doc) { s0 = d.ScrollStats() })
	busy(t, tp, 1500*time.Millisecond)
	drifts := []float64{1.4, -0.9, 2.1, -1.7, 0.6, -2.3, 1.1, -0.5, 1.8, -1.3}
	for i := 0; i < 20; i++ {
		tp.TouchScroll(540, 1200, drifts[i%len(drifts)], 42.3)
	}
	var st ScrollStats
	tp.do(func(d *Doc) { st = d.ScrollStats() })
	if got := st.CompositorScrolls - s0.CompositorScrolls; got < 15 {
		t.Errorf("CompositorScrolls delta = %d, want >= 15 (%s)", got, st)
	}
	if got := st.LoopScrolls - s0.LoopScrolls; got != 0 {
		t.Errorf("LoopScrolls delta = %d, want 0 (%s)", got, st)
	}
	if got := st.Drops - s0.Drops; got != 0 {
		t.Errorf("Drops delta = %d, want 0 (%s)", got, st)
	}
}

// TestTouchScrollHorizontalCarouselStillScrollsLoop verifies that horizontal
// drags over a nested horizontal scroll container (e.g. a category carousel)
// still reach the loop and scroll the carousel horizontally.
func TestTouchScrollHorizontalCarouselStillScrollsLoop(t *testing.T) {
	t.Parallel()
	page := `<!doctype html><meta name=viewport content="width=device-width,initial-scale=1"><style>
body{margin:0}
#car{width:400px;height:120px;overflow-x:auto;white-space:nowrap}
#car>div{width:2000px;height:100px}
#tall{height:4000px}
</style><div id=car><div>carousel</div></div><div id=tall>body</div>`
	s := newServer(t, map[string]string{"/p": page})
	tp := newWebPage(t, func(c *Config) {
		c.Width, c.Height, c.DPR = 800, 1600, 2
		c.MobileViewport = true
		c.MaxTouchPoints = 5
	})
	tp.load(s.URL + "/p")
	waitCommit(t, tp)
	// Swipe horizontally inside the carousel (x=400, y=100 device px = 200, 50 CSS px).
	tp.TouchScroll(400, 100, 160, 8)
	wantJSSoon(t, tp, "document.getElementById('car').scrollLeft > 50", "true")
}

// TestDirectScrollBlitFractionalDPR verifies that the direct-paint scroll-blit
// fast path shifts the previous frame and repaints only the exposed strip even
// at non-power-of-2 phone DPRs (2.6, 3.0), where (scrollY - prevY) * dpr has
// 1-ULP floating-point rounding error.
func TestDirectScrollBlitFractionalDPR(t *testing.T) {
	t.Parallel()
	s := newServer(t, map[string]string{"/p": stripesPage("", "")})
	for _, dpr := range []float64{2.6, 3.0} {
		fl := &frameLog{}
		tp := newTestPage(t, false, func(c *Config) {
			c.Width = int(412 * dpr)
			c.Height = int(800 * dpr)
			c.DPR = dpr
			c.MobileViewport = true
			c.MaxTouchPoints = 5
			c.OnFrame = fl.onFrame
		})
		tp.directPaint.Store(true)
		tp.load(s.URL + "/p")
		tp.idle()
		var blits0 int
		tp.do(func(d *Doc) { blits0 = d.ds.p.tiles.stats.blits })
		for i := 0; i < 6; i++ {
			tp.TouchScroll(200, 400, 0, 100)
			tp.idle()
		}
		var blits1 int
		tp.do(func(d *Doc) { blits1 = d.ds.p.tiles.stats.blits })
		if blits1-blits0 < 4 {
			t.Errorf("dpr=%v: direct scroll blits=%d, want >= 4", dpr, blits1-blits0)
		}
	}
}

// TestCompositorEmitsScrollIndicatorWithFrame verifies that compositor-side
// scrolling reports the updated overlay scroll indicator synchronously before
// presenting the frame, even while the event loop is blocked, so the UI paints
// the indicator in the same Present() instead of a second redundant Present().
func TestCompositorEmitsScrollIndicatorWithFrame(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var events []string
	gotInd := make(chan ScrollIndicator, 8)
	gotFrame := make(chan struct{}, 8)
	fl := &frameLog{}
	tp := newCompPage(t, stripesPage("", ""), fl, func(c *Config) {
		c.Width, c.Height, c.DPR = 800, 1600, 2
		c.MobileViewport = true
		c.MaxTouchPoints = 5
		c.OnScrollIndicator = func(s ScrollIndicator) {
			mu.Lock()
			events = append(events, "ind")
			mu.Unlock()
			select {
			case gotInd <- s:
			default:
			}
		}
		origFrame := c.OnFrame
		c.OnFrame = func(img *image.RGBA, dirty image.Rectangle) {
			mu.Lock()
			events = append(events, "frame")
			mu.Unlock()
			select {
			case gotFrame <- struct{}{}:
			default:
			}
			if origFrame != nil {
				origFrame(img, dirty)
			}
		}
	})
	tp.idle()
	// Drain any initial indicator and frame.
	for len(gotInd) > 0 {
		<-gotInd
	}
	for len(gotFrame) > 0 {
		<-gotFrame
	}
	mu.Lock()
	events = events[:0]
	mu.Unlock()

	busy(t, tp, 800*time.Millisecond)
	tp.TouchScroll(400, 800, 0, 240)
	select {
	case ind := <-gotInd:
		if !(ind.V[0] > 0 && ind.V[1] > ind.V[0]) {
			t.Errorf("unexpected scroll indicator %+v", ind)
		}
	case <-time.After(300 * time.Millisecond):
		t.Fatal("OnScrollIndicator did not fire with compositor frame while loop was busy")
	}
	select {
	case <-gotFrame:
	case <-time.After(300 * time.Millisecond):
		t.Fatal("OnFrame did not follow OnScrollIndicator while loop was busy")
	}
	mu.Lock()
	evs := append([]string(nil), events...)
	mu.Unlock()
	if len(evs) < 2 || evs[0] != "ind" || evs[1] != "frame" {
		t.Errorf("event order = %v, want [ind frame ...]", evs)
	}
}

// TestOverRowOpaqueMatchesReference verifies overRow pixel equality across
// transparent, translucent, opaque, and mixed runs.
func TestOverRowOpaqueMatchesReference(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewSource(7))
	overRef := func(d, s []uint8) {
		n := min(len(d), len(s)) &^ 3
		for i := 0; i < n; i += 4 {
			a := uint32(s[i+3])
			switch a {
			case 0:
			case 255:
				d[i], d[i+1], d[i+2], d[i+3] = s[i], s[i+1], s[i+2], 255
			default:
				ia := 255 - a
				d[i] = s[i] + uint8((uint32(d[i])*ia+127)/255)
				d[i+1] = s[i+1] + uint8((uint32(d[i+1])*ia+127)/255)
				d[i+2] = s[i+2] + uint8((uint32(d[i+2])*ia+127)/255)
				d[i+3] = uint8(a + (uint32(d[i+3])*ia+127)/255)
			}
		}
	}
	for _, nPx := range []int{1, 2, 3, 4, 7, 16, 63, 1080} {
		for mode := 0; mode < 4; mode++ {
			d1 := make([]uint8, 4*nPx)
			d2 := make([]uint8, 4*nPx)
			s := make([]uint8, 4*nPx)
			rng.Read(d1)
			copy(d2, d1)
			rng.Read(s)
			for i := 0; i < len(s); i += 4 {
				switch mode {
				case 0: // all opaque (solid sticky header)
					s[i+3] = 255
				case 1: // all transparent
					s[i], s[i+1], s[i+2], s[i+3] = 0, 0, 0, 0
				case 2: // mixed opaque runs + transparent + translucent
					switch (i / 4) % 11 {
					case 0, 1:
						s[i], s[i+1], s[i+2], s[i+3] = 0, 0, 0, 0
					case 2:
						s[i+3] = 128
						s[i] /= 2
						s[i+1] /= 2
						s[i+2] /= 2
					default:
						s[i+3] = 255
					}
				case 3: // arbitrary premultiplied alpha
					a := uint32(s[i+3])
					s[i] = uint8(uint32(s[i]) * a / 255)
					s[i+1] = uint8(uint32(s[i+1]) * a / 255)
					s[i+2] = uint8(uint32(s[i+2]) * a / 255)
				}
			}
			overRow(d1, s)
			overRef(d2, s)
			for i := range d1 {
				if d1[i] != d2[i] {
					t.Fatalf("nPx=%d mode=%d byte %d: got %d want %d", nPx, mode, i, d1[i], d2[i])
				}
			}
		}
	}
}
