package deeprun

import (
	"image"
	"math"
	"strings"
	"testing"
)

func TestDeterminism(t *testing.T) {
	run := func(seed uint64) (float64, float64, int, State, uint64) {
		g := New(seed, 0)
		g.Press() // start
		for frame := 0; frame < 600 && g.State == StatePlaying; frame++ {
			if frame%23 == 0 {
				g.Press()
			}
			g.Step(FixedDT)
		}
		return g.FishY, g.Distance, g.Score(), g.State, g.TickCount
	}

	y1, d1, s1, st1, t1 := run(0x123456789abcdef0)
	y2, d2, s2, st2, t2 := run(0x123456789abcdef0)
	if y1 != y2 || d1 != d2 || s1 != s2 || st1 != st2 || t1 != t2 {
		t.Fatalf("same seed diverged: (%v,%v,%d,%v,%d) vs (%v,%v,%d,%v,%d)",
			y1, d1, s1, st1, t1, y2, d2, s2, st2, t2)
	}
	if t1 == 0 || d1 <= 0 {
		t.Fatalf("game did not progress: ticks=%d dist=%v", t1, d1)
	}

	// Verify two different seeds produce different obstacle courses.
	a := New(1111, 0)
	b := New(2222, 0)
	a.Start()
	b.Start()
	for i := 0; i < 180; i++ {
		a.FishY = WorldH * 0.5
		a.FishVY = 0
		b.FishY = WorldH * 0.5
		b.FishVY = 0
		a.Step(FixedDT)
		b.Step(FixedDT)
	}
	if a.Obstacles == b.Obstacles {
		t.Fatal("distinct seeds produced identical obstacle arrays")
	}
}

func TestSpeedCurve(t *testing.T) {
	if s := SpeedAt(0); s != BaseSpeed {
		t.Fatalf("SpeedAt(0) = %v, want %v", s, BaseSpeed)
	}
	if s := SpeedAt(-10); s != BaseSpeed {
		t.Fatalf("SpeedAt(-10) = %v, want %v", s, BaseSpeed)
	}
	prev := SpeedAt(0)
	for _, d := range []float64{10, 50, 100, 250, 500, 1000, 5000, 50000} {
		cur := SpeedAt(d)
		if cur <= prev {
			t.Fatalf("SpeedAt(%v) = %v <= prev %v (not strictly increasing)", d, cur, prev)
		}
		if cur >= MaxSpeed {
			t.Fatalf("SpeedAt(%v) = %v >= MaxSpeed %v", d, cur, MaxSpeed)
		}
		prev = cur
	}
}

func TestScoringAndBubbles(t *testing.T) {
	g := New(42, 10)
	g.Start()
	g.nextSpawn = 1e9 // clear water for scoring test
	g.nextBubble = 1e9
	// Place a bonus bubble directly ahead of the fish.
	g.Bubbles[0] = Bubble{
		Active: true,
		X:      FishX + 12,
		Y:      g.FishY,
		BaseY:  g.FishY,
		R:      7.0,
	}
	for i := 0; i < 60; i++ {
		g.FishVY = 0 // hold steady depth to swim straight into the bubble
		g.Step(FixedDT)
	}
	if g.BubblesCollected != 1 {
		t.Fatalf("BubblesCollected = %d, want 1", g.BubblesCollected)
	}
	if g.Bonus != BubbleBonusMeters {
		t.Fatalf("Bonus = %d, want %d", g.Bonus, BubbleBonusMeters)
	}
	if g.Distance < 4.5 || g.Distance > 6.5 {
		t.Fatalf("Distance after 1s = %.2f m, want ~5 m", g.Distance)
	}
	if g.Score() != int(g.Distance)+BubbleBonusMeters {
		t.Fatalf("Score() = %d, want %d", g.Score(), int(g.Distance)+BubbleBonusMeters)
	}
	if g.Best != g.Score() {
		t.Fatalf("Best = %d, want updated to %d", g.Best, g.Score())
	}
}

func TestCollisionsAndFairHitboxes(t *testing.T) {
	// 1. Hook barb collision and fair clearance behind the hook shank.
	g := New(7, 0)
	g.Start()
	g.nextSpawn = 1e9
	g.FishY = 100
	g.FishVY = 0
	// Hook shank at FishX-14 (bends left): fish left edge is FishX-10.5 -> safe!
	g.Obstacles[0] = Obstacle{Active: true, Kind: ObsHook, X: FishX - 14, Y: 105, W: 16, H: 105, SpeedMul: 1}
	g.Step(FixedDT)
	if g.State != StatePlaying {
		t.Fatalf("passing behind hook shank triggered unfair collision")
	}
	g.Obstacles[0] = Obstacle{Active: true, Kind: ObsHook, X: FishX + 4, Y: 105, W: 16, H: 105, SpeedMul: 1}
	g.Step(FixedDT)
	if g.State != StateGameOver {
		t.Fatalf("hook barb did not trigger GameOver (state=%v)", g.State)
	}

	// 2. Fishing line collision above hook.
	g = New(7, 0)
	g.Start()
	g.nextSpawn = 1e9
	g.FishY = 40
	g.Obstacles[0] = Obstacle{Active: true, Kind: ObsHook, X: FishX + 2, Y: 120, W: 16, H: 120, SpeedMul: 1}
	g.Step(FixedDT)
	if g.State != StateGameOver {
		t.Fatalf("fishing line did not trigger GameOver (state=%v)", g.State)
	}

	// 3. Net collision and fair inset grazing.
	g = New(7, 0)
	g.Start()
	g.nextSpawn = 1e9
	g.FishY = 140
	g.FishVY = 0
	// Net top at Y=148: fish bottom is 140+6=146 < 148+3=151 -> safe!
	g.Obstacles[0] = Obstacle{Active: true, Kind: ObsNet, X: FishX, Y: 148, W: 36, H: WorldH - 148, SpeedMul: 1}
	g.Step(FixedDT)
	if g.State != StatePlaying {
		t.Fatalf("grazing above net top triggered unfair collision")
	}
	// Move fish into the net body -> collision.
	g.FishY = 165
	g.Step(FixedDT)
	if g.State != StateGameOver {
		t.Fatalf("net body did not trigger GameOver")
	}

	// 4. Jellyfish bell collision vs lower tentacle grazing.
	g = New(7, 0)
	g.Start()
	g.nextSpawn = 1e9
	g.FishY = 115
	g.FishVY = 0
	// Bell at Y=95 (hitbox bottom 101); fish top is 109 -> safe under tentacles!
	g.Obstacles[0] = Obstacle{Active: true, Kind: ObsJelly, X: FishX, Y: 95, BaseY: 95, Amp: 0, SpeedMul: 1}
	g.Step(FixedDT)
	if g.State != StatePlaying {
		t.Fatalf("passing under jellyfish tentacles triggered unfair collision")
	}
	g.FishY = 95
	g.Step(FixedDT)
	if g.State != StateGameOver {
		t.Fatalf("jellyfish bell did not trigger GameOver")
	}
}

func TestPauseResumeAndGameOverRestart(t *testing.T) {
	g := New(99, 0)
	if n := g.Step(0.05); n != 0 {
		t.Fatalf("StateReady stepped %d ticks, want 0", n)
	}
	g.Press()
	if g.State != StatePlaying {
		t.Fatalf("state after Press = %v, want StatePlaying", g.State)
	}
	g.Step(0.1)
	ticksBefore := g.TickCount
	distBefore := g.Distance

	g.Pause()
	if g.State != StatePaused {
		t.Fatalf("state after Pause = %v, want StatePaused", g.State)
	}
	if n := g.Step(0.1); n != 0 {
		t.Fatalf("StatePaused stepped %d ticks, want 0", n)
	}
	if g.TickCount != ticksBefore || g.Distance != distBefore {
		t.Fatal("game state changed while paused")
	}

	g.Resume()
	if g.State != StatePlaying {
		t.Fatalf("state after Resume = %v, want StatePlaying", g.State)
	}
	if n := g.Step(FixedDT * 2); n == 0 {
		t.Fatal("game did not advance after Resume")
	}

	// Force game over and verify restart cooldown debounce.
	g.State = StateGameOver
	g.GameOverAge = 0
	g.Best = 123
	if g.Press() {
		t.Fatal("immediate Press during GameOver cooldown should be debounced")
	}
	g.AdvanceGameOver(RestartCooldown + 0.05)
	if !g.Press() {
		t.Fatal("Press after cooldown should restart")
	}
	if g.State != StatePlaying {
		t.Fatalf("state after restart = %v, want StatePlaying", g.State)
	}
	if g.Score() != 0 || g.Best != 123 {
		t.Fatalf("after restart: score=%d best=%d, want 0 and 123", g.Score(), g.Best)
	}
}

func TestRenderRGBASmokeAndPalette(t *testing.T) {
	g := New(1234, 88)
	g.Start()
	g.Obstacles[0] = Obstacle{Active: true, Kind: ObsHook, X: 220, Y: 96, W: 16, H: 96, SpeedMul: 1}
	g.Obstacles[1] = Obstacle{Active: true, Kind: ObsNet, X: 320, Y: 145, W: 36, H: 75, SpeedMul: 1}
	g.Obstacles[2] = Obstacle{Active: true, Kind: ObsJelly, X: 400, Y: 100, BaseY: 100, Amp: 12, SpeedMul: 1}
	g.Bubbles[0] = Bubble{Active: true, X: 160, Y: 80, BaseY: 80, R: 7}
	g.Popups[0] = Popup{Active: true, X: 130, Y: 70, Age: 0.1, Points: BubbleBonusMeters}

	rend := NewRenderer()
	img := image.NewRGBA(image.Rect(0, 0, CanvasW, CanvasH))
	rend.Render(img, g)

	// Verify key Ombrine palette tones appear in the rendered pixels:
	// ink water (#102B40), sea-glass body (#85E6D0), copper tail (#FFB577).
	var sawInk, sawSeaGlass, sawCopper bool
	for y := 0; y < CanvasH; y++ {
		for x := 0; x < CanvasW; x++ {
			off := y*img.Stride + x*4
			r, gr, b := img.Pix[off], img.Pix[off+1], img.Pix[off+2]
			if r >= 0x0C && r <= 0x16 && gr >= 0x24 && gr <= 0x34 && b >= 0x36 && b <= 0x4A {
				sawInk = true
			}
			if r >= 0x7A && r <= 0x92 && gr >= 0xDC && gr <= 0xF0 && b >= 0xC6 && b <= 0xDA {
				sawSeaGlass = true
			}
			if r >= 0xF0 && gr >= 0xA8 && gr <= 0xC2 && b >= 0x6A && b <= 0x84 {
				sawCopper = true
			}
		}
	}
	if !sawInk || !sawSeaGlass || !sawCopper {
		t.Fatalf("rendered frame missing Ombrine palette: ink=%v seaGlass=%v copper=%v", sawInk, sawSeaGlass, sawCopper)
	}
}

func TestRenderASCII(t *testing.T) {
	g := New(55, 20)
	g.Obstacles[0] = Obstacle{Active: true, Kind: ObsHook, X: 200, Y: 110, W: 16, H: 110, SpeedMul: 1}
	g.Obstacles[1] = Obstacle{Active: true, Kind: ObsNet, X: 310, Y: 150, W: 36, H: 70, SpeedMul: 1}
	g.Obstacles[2] = Obstacle{Active: true, Kind: ObsJelly, X: 400, Y: 95, BaseY: 95, SpeedMul: 1}
	g.Bubbles[0] = Bubble{Active: true, X: 160, Y: 70, BaseY: 70, R: 7}

	var grid ASCIIGrid
	RenderASCII(g, &grid)
	s := grid.String()

	for _, want := range []string{"><(((º>", "|", "J", "#", "@", "o"} {
		if !strings.Contains(s, want) {
			t.Errorf("ASCII render lacks %q:\n%s", want, s)
		}
	}
	lines := strings.Split(s, "\n")
	if len(lines) != ASCIIRows {
		t.Fatalf("ASCII rows = %d, want %d", len(lines), ASCIIRows)
	}

	// Obstacles and bubbles just past the left edge (-10 < X < 0) must clip
	// off-screen instead of truncating toward zero back into column 0.
	g2 := New(55, 0)
	g2.Obstacles[0] = Obstacle{Active: true, Kind: ObsHook, X: -4, Y: 110, W: 16, H: 110, SpeedMul: 1}
	g2.Obstacles[1] = Obstacle{Active: true, Kind: ObsJelly, X: -3, Y: 95, BaseY: 95, SpeedMul: 1}
	g2.Bubbles[0] = Bubble{Active: true, X: -2, Y: 70, BaseY: 70, R: 7}
	RenderASCII(g2, &grid)
	for r := 0; r < ASCIIRows; r++ {
		if ch := grid.Cells[r][0]; ch == '|' || ch == 'J' || ch == '@' || ch == 'o' {
			t.Errorf("off-screen left item leaked into col 0 row %d: %q", r, ch)
		}
	}
}

func TestZeroAllocSteadyState(t *testing.T) {
	g := New(777, 50)
	g.Start()
	g.Obstacles[0] = Obstacle{Active: true, Kind: ObsHook, X: 260, Y: 90, W: 16, H: 90, SpeedMul: 1}
	g.Obstacles[1] = Obstacle{Active: true, Kind: ObsNet, X: 360, Y: 150, W: 36, H: 70, SpeedMul: 1}
	g.Obstacles[2] = Obstacle{Active: true, Kind: ObsJelly, X: 420, Y: 110, BaseY: 110, Amp: 14, Freq: 2.5, SpeedMul: 1}
	g.Bubbles[0] = Bubble{Active: true, X: 180, Y: 100, BaseY: 100, R: 7}

	rend := NewRenderer()
	img := image.NewRGBA(image.Rect(0, 0, CanvasW, CanvasH))
	var ascii ASCIIGrid

	stepAllocs := testing.AllocsPerRun(100, func() {
		g.FishY = WorldH * 0.5
		g.FishVY = 0
		g.State = StatePlaying
		g.Obstacles[0].X = 260
		g.Obstacles[1].X = 360
		g.Obstacles[2].X = 420
		g.Step(FixedDT)
	})
	if stepAllocs != 0 {
		t.Errorf("Game.Step allocated %.1f times per call, want 0", stepAllocs)
	}

	renderAllocs := testing.AllocsPerRun(50, func() {
		rend.Render(img, g)
	})
	if renderAllocs != 0 {
		t.Errorf("Renderer.Render allocated %.1f times per call, want 0", renderAllocs)
	}

	asciiAllocs := testing.AllocsPerRun(100, func() {
		RenderASCII(g, &ascii)
		_ = ascii.Bytes()
	})
	if asciiAllocs != 0 {
		t.Errorf("RenderASCII+Bytes allocated %.1f times per call, want 0", asciiAllocs)
	}
}

func TestStepAndAdvanceGameOverBounds(t *testing.T) {
	g := New(13, 0)
	g.Start()
	g.nextSpawn = 1e9
	ticksBefore := g.TickCount
	distBefore := g.Distance

	for _, bad := range []float64{0, -0.05, math.NaN(), math.Inf(1), math.Inf(-1)} {
		if n := g.Step(bad); n != 0 {
			t.Errorf("Step(%v) = %d, want 0", bad, n)
		}
	}
	if g.TickCount != ticksBefore || g.Distance != distBefore {
		t.Fatalf("invalid Step deltas mutated game: ticks %d->%d dist %v->%v", ticksBefore, g.TickCount, distBefore, g.Distance)
	}

	// Huge dt must be clamped to MaxStepDT / maxSub.
	if n := g.Step(10.0); n != maxSub {
		t.Errorf("Step(10.0) stepped %d ticks, want %d (clamped)", n, maxSub)
	}

	// AdvanceGameOver ignores NaN, +-Inf, and <= 0.
	g.State = StateGameOver
	g.GameOverAge = 0.05
	for _, bad := range []float64{0, -1, math.NaN(), math.Inf(1), math.Inf(-1)} {
		g.AdvanceGameOver(bad)
	}
	if g.GameOverAge != 0.05 {
		t.Errorf("AdvanceGameOver with invalid inputs changed GameOverAge to %v, want 0.05", g.GameOverAge)
	}
}
