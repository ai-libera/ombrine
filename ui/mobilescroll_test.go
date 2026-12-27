package ui

import (
	"context"
	"fmt"
	"image"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"browser/engine"
	"browser/platform"
)

// TestGestureVerticalRailLocksJitter verifies that a vertical swipe with
// realistic small horizontal finger drift locks onto the vertical scroll rail
// (DX == 0 during pan, VX == 0 on fling release) so the compositor fast path
// is not bypassed by thumb wobble.
func TestGestureVerticalRailLocksJitter(t *testing.T) {
	g := newGestureRec(21) // 8 dp at 2.625 DPR
	g.Feed(gev(platform.TouchStart, 0, 0, gp(0, 540, 1600)))
	var got []gesture
	for i := 1; i <= 15; i++ {
		x := 540.0 + math.Sin(float64(i)*0.7)*4.0 + float64(i)*0.4
		y := 1600.0 - float64(i)*40.0
		got = append(got, g.Feed(gev(platform.TouchMove, int64(i*16), -1, gp(0, x, y)))...)
	}
	pans := 0
	for _, ev := range got {
		if ev.Kind == gPan {
			pans++
			if ev.DX != 0 {
				t.Errorf("vertical swipe emitted non-zero DX=%v (DY=%v)", ev.DX, ev.DY)
			}
		}
	}
	if pans < 10 {
		t.Fatalf("expected >= 10 gPan events, got %d", pans)
	}
	end := g.Feed(gev(platform.TouchEnd, 16*16, 0, gp(0, 546, 960)))
	if len(end) != 1 || end[0].Kind != gPanEnd {
		t.Fatalf("end = %+v", end)
	}
	if end[0].VX != 0 {
		t.Errorf("vertical fling emitted non-zero VX=%v (VY=%v)", end[0].VX, end[0].VY)
	}
	if end[0].VY < 1500 {
		t.Errorf("vertical fling VY=%v too low", end[0].VY)
	}
}

// TestTouchOverlayRectsSkipsEmptyHBar verifies that an active vertical-only
// overlay scroll indicator does not produce a phantom (0,0)-(3,3) dirty rect
// from applying Inset(-1,-1,-1,-1) to an empty horizontal bar rect.
func TestTouchOverlayRectsSkipsEmptyHBar(t *testing.T) {
	h := startTouch(t, 1080, 2280, 2.625, true, Config{})
	var rects []image.Rectangle
	h.call(func() {
		b := h.b
		b.buf = image.NewRGBA(image.Rect(0, 0, b.w, b.h))
		pw, ph := b.pageSize()
		b.tch.ov.ind = tindState{
			t:  b.cur(),
			at: time.Now(),
			s: engine.ScrollIndicator{
				Rect: image.Rect(0, 0, pw, ph),
				V:    [2]float64{0.1, 0.25},
			},
		}
		rects = b.touchOverlayRects(b.touchOverlayLayout())
	})
	if len(rects) != 1 {
		t.Fatalf("expected 1 overlay rect (vbar only), got %d: %v", len(rects), rects)
	}
	if rects[0].Min.X < 900 || rects[0].Dx() > 40 {
		t.Errorf("unexpected vbar rect %v (want narrow strip on right edge)", rects[0])
	}
}

// TestPhoneScrollNoDuplicateIndicatorPresent verifies that touch scrolling on
// a phone layout does not double-present every scroll step due to delayed
// OnScrollIndicator updates arriving in separate render() passes.
func TestPhoneScrollNoDuplicateIndicatorPresent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, makeArticleHTML())
	}))
	t.Cleanup(srv.Close)

	const (
		phoneW     = 1080
		phoneH     = 2280
		phoneScale = 2.625
	)
	mw := newMobileScrollWin(t, phoneW, phoneH, phoneScale)
	done := make(chan error, 1)
	started := make(chan *Browser, 1)
	go func() {
		done <- run(Config{
			Window:    mw,
			Home:      srv.URL + "/",
			Width:     phoneW,
			Height:    phoneH,
			Scripting: true,
			Quiet:     true,
		}, func(b *Browser) { started <- b })
	}()
	b := <-started
	callUI := func(fn func()) {
		ch := make(chan struct{})
		b.postUser(func() { fn(); close(ch) })
		<-ch
	}
	t.Cleanup(func() {
		callUI(func() { b.quit = true })
		<-done
	})

	var pg *engine.Page
	var origin image.Point
	callUI(func() {
		pg = b.cur().page
		origin = b.pageOrigin()
	})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := pg.WaitIdle(ctx); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)

	mw.resetStats()
	var s0 engine.ScrollStats
	pg.Do(ctx, func(d *engine.Doc) { s0 = d.ScrollStats() })

	// 20 realistic vertical drag steps (no fling at end).
	x0, y0 := float64(origin.X+540), float64(origin.Y+1600)
	mw.inject(platform.TouchEvent{Phase: platform.TouchStart, Time: 100, Changed: 0, Points: []platform.TouchPoint{{ID: 1, X: x0, Y: y0, Pressure: 1}}})
	time.Sleep(20 * time.Millisecond)
	// Pace input by completed presents so slow instrumentation does not
	// coalesce most of the drag before the first frame can be read.
	presentCount := func() int {
		mw.mu.Lock()
		defer mw.mu.Unlock()
		return mw.presentCalls
	}
	const steps = 20
	for i := 1; i <= steps; i++ {
		before := presentCount()
		cx := x0 + math.Sin(float64(i))*3.0
		cy := y0 - float64(i)*35.0
		mw.inject(platform.TouchEvent{Phase: platform.TouchMove, Time: int64(100 + i*20), Changed: -1, Points: []platform.TouchPoint{{ID: 1, X: cx, Y: cy, Pressure: 1}}})
		waitUntil(t, "drag frame", func() bool { return presentCount() > before })
	}
	mw.inject(platform.TouchEvent{Phase: platform.TouchEnd, Time: 800, Changed: 0, Points: []platform.TouchPoint{{ID: 1, X: x0, Y: y0 - 700, Pressure: 0}}})
	time.Sleep(200 * time.Millisecond)

	var s1 engine.ScrollStats
	pg.Do(ctx, func(d *engine.Doc) { s1 = d.ScrollStats() })
	mw.mu.Lock()
	presents := mw.presentCalls
	directs := mw.directPresents
	mw.mu.Unlock()
	compScrolls := s1.CompositorScrolls - s0.CompositorScrolls
	loopScrolls := s1.LoopScrolls - s0.LoopScrolls
	if loopScrolls != 0 {
		t.Errorf("loopScrolls = %d, want 0 (realistic drag should stay on compositor)", loopScrolls)
	}
	// Either the loop or the compositor can present an accepted scroll.
	// Count both against the number of moves, allowing for prepaint.
	if compScrolls < steps {
		t.Errorf("compositor accepted %d of %d moves", compScrolls, steps)
	}
	if presents > steps+4 {
		t.Errorf("%d presents for %d moves (duplicate indicator updates)", presents, steps)
	}
	if directs < steps/2 {
		t.Errorf("%d direct presents for %d moves", directs, steps)
	}
}

// TestTouchDragImmediateConsentWhenBusy verifies that on a page without
// blocking touch listeners or custom touch-action, dragging past slop begins
// compositor scrolling immediately without waiting for touchAckTimeout (200ms)
// while the page's event loop is busy in JS.
func TestTouchDragImmediateConsentWhenBusy(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><meta name=viewport content="width=device-width,initial-scale=1"><title>ready</title><body style="margin:0"><div style="height:6000px;background:linear-gradient(#fff,#eee)">tall</div></body>`)
	}))
	t.Cleanup(srv.Close)

	const (
		phoneW     = 800
		phoneH     = 1600
		phoneScale = 2.0
	)
	mw := newMobileScrollWin(t, phoneW, phoneH, phoneScale)
	done := make(chan error, 1)
	started := make(chan *Browser, 1)
	go func() {
		done <- run(Config{
			Window:    mw,
			Home:      srv.URL + "/",
			Width:     phoneW,
			Height:    phoneH,
			Scripting: true,
			Quiet:     true,
		}, func(b *Browser) { started <- b })
	}()
	b := <-started
	callUI := func(fn func()) {
		ch := make(chan struct{})
		b.postUser(func() { fn(); close(ch) })
		<-ch
	}
	t.Cleanup(func() {
		callUI(func() { b.quit = true })
		<-done
	})

	var pg *engine.Page
	var origin image.Point
	callUI(func() {
		pg = b.cur().page
		origin = b.pageOrigin()
	})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := pg.WaitIdle(ctx); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)

	// Block the event loop for 450ms in JS.
	pg.Eval(`(function(){var t=Date.now(); while(Date.now()-t<450){}})()`)
	time.Sleep(30 * time.Millisecond)

	mw.resetStats()
	x0, y0 := float64(origin.X+400), float64(origin.Y+1000)
	tStart := time.Now()
	mw.inject(platform.TouchEvent{Phase: platform.TouchStart, Time: 100, Changed: 0, Points: []platform.TouchPoint{{ID: 1, X: x0, Y: y0, Pressure: 1}}})
	mw.inject(platform.TouchEvent{Phase: platform.TouchMove, Time: 116, Changed: -1, Points: []platform.TouchPoint{{ID: 1, X: x0, Y: y0 - 80, Pressure: 1}}})

	// Wait for the first presented scroll frame while the loop is still blocked.
	deadline := time.Now().Add(120 * time.Millisecond)
	gotFrame := false
	for time.Now().Before(deadline) {
		mw.mu.Lock()
		n := mw.presentCalls
		mw.mu.Unlock()
		if n > 0 {
			gotFrame = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	lat := time.Since(tStart)
	mw.inject(platform.TouchEvent{Phase: platform.TouchEnd, Time: 200, Changed: 0, Points: []platform.TouchPoint{{ID: 1, X: x0, Y: y0 - 80, Pressure: 0}}})
	if !gotFrame {
		t.Fatalf("no scroll frame arrived within 120ms while event loop was busy (stalled on touchConsent 200ms timeout)")
	}
	t.Logf("immediate-consent scroll frame latency while loop busy: %v", lat)
}
