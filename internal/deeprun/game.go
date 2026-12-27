// Package deeprun implements "Deep run", an original one-button endless
// swimmer game for Ombrine's internal pages and offline error page.
//
// The simulation is deterministic (seeded xorshift64* PRNG, fixed 60 Hz
// timestep), bounded (fixed-size obstacle/bubble pools, capped step
// delta), and performs zero heap allocations per frame in steady state.
package deeprun

import "math"

// Logical arena dimensions (CSS px at 1x) and fixed physics parameters.
const (
	WorldW = 480.0
	WorldH = 220.0

	CanvasW = 480
	CanvasH = 220

	FixedDT   = 1.0 / 60.0
	MaxStepDT = 0.1
	maxSub    = 6

	FishX        = 96.0
	FishHitHalfW = 10.5
	FishHitHalfH = 6.0

	SurfaceY  = 10.0
	FloorY    = WorldH - 12.0
	Gravity   = 460.0
	FlapVY    = -185.0
	MaxFallVY = 260.0

	BaseSpeed         = 125.0
	MaxSpeed          = 290.0
	SpeedHalfDist     = 500.0
	PixelsPerMeter    = 25.0
	BubbleBonusMeters = 15

	RestartCooldown = 0.25

	maxObstacles = 12
	maxBubbles   = 8
	maxAmbient   = 10
	maxPopups    = 4

	defaultSeed uint64 = 0x4f6d6272696e6501
)

// State is the lifecycle state of a Deep run session.
type State uint8

const (
	StateReady State = iota
	StatePlaying
	StatePaused
	StateGameOver
)

// ObstacleKind identifies the three hazard types.
type ObstacleKind uint8

const (
	ObsHook  ObstacleKind = iota // fishing hook on a line from the surface
	ObsNet                       // woven fishing net rising from the floor
	ObsJelly                     // drifting, bobbing jellyfish
)

// Obstacle is one hazard in the arena.
type Obstacle struct {
	Active   bool
	Kind     ObstacleKind
	X, Y     float64 // anchor position (hook: barb bottom; net: top center; jelly: bell center)
	W, H     float64 // net width/height or hook/jelly dimensions
	BaseY    float64 // jellyfish oscillation center
	Amp      float64 // jellyfish oscillation amplitude
	Phase    float64 // jellyfish oscillation phase
	Freq     float64 // jellyfish oscillation frequency (rad/s)
	SpeedMul float64 // relative horizontal drift multiplier
}

// Bubble is an optional bonus pickup worth BubbleBonusMeters metres.
type Bubble struct {
	Active bool
	X, Y   float64
	BaseY  float64
	Phase  float64
	R      float64
}

// Popup is a brief floating indicator when a bonus bubble is collected.
type Popup struct {
	Active bool
	X, Y   float64
	Age    float64
	Points int
}

// AmbientBubble is a decorative background bubble (disabled under reduced motion).
type AmbientBubble struct {
	X, Y  float64
	R     float64
	Vy    float64
	Phase float64
}

// Game holds the complete deterministic state of a Deep run session.
// All pools are fixed-size arrays so steady-state updates allocate nothing.
type Game struct {
	Seed          uint64
	rng           uint64
	State         State
	ReducedMotion bool

	FishY     float64
	FishVY    float64
	FlapAnim  float64
	SwimPhase float64

	Distance    float64 // distance swum in metres
	Bonus       int     // bonus metres from bubbles
	Best        int     // highest score reached (metres)
	Speed       float64 // current scroll speed (world units/s)
	Elapsed     float64 // active play seconds
	GameOverAge float64 // seconds since collision (for restart debounce)

	TickCount        uint64
	BubblesCollected int

	accum       float64
	nextSpawn   float64
	nextBubble  float64
	lastKind    ObstacleKind
	sameKindRun int

	Obstacles [maxObstacles]Obstacle
	Bubbles   [maxBubbles]Bubble
	Popups    [maxPopups]Popup
	Ambient   [maxAmbient]AmbientBubble
}

// New creates a new game seeded with seed (0 uses a fixed default seed)
// and initialized with the player's stored best score.
func New(seed uint64, best int) *Game {
	if seed == 0 {
		seed = defaultSeed
	}
	if best < 0 {
		best = 0
	}
	g := &Game{Seed: seed, Best: best}
	g.Reset()
	return g
}

// Reset returns the game to StateReady with the configured Seed, keeping
// Best and ReducedMotion intact.
func (g *Game) Reset() {
	g.rng = g.Seed
	if g.rng == 0 {
		g.rng = defaultSeed
	}
	g.State = StateReady
	g.FishY = WorldH * 0.5
	g.FishVY = 0
	g.FlapAnim = 0
	g.SwimPhase = 0
	g.Distance = 0
	g.Bonus = 0
	g.Speed = BaseSpeed
	g.Elapsed = 0
	g.GameOverAge = 0
	g.TickCount = 0
	g.BubblesCollected = 0
	g.accum = 0
	g.nextSpawn = 120.0
	g.nextBubble = 175.0
	g.lastKind = ObsJelly
	g.sameKindRun = 0
	g.Obstacles = [maxObstacles]Obstacle{}
	g.Bubbles = [maxBubbles]Bubble{}
	g.Popups = [maxPopups]Popup{}
	for i := range g.Ambient {
		g.Ambient[i] = AmbientBubble{
			X:     g.randRange(12, WorldW-12),
			Y:     g.randRange(SurfaceY+10, FloorY-8),
			R:     g.randRange(1.5, 3.6),
			Vy:    g.randRange(10, 24),
			Phase: g.randRange(0, 2*math.Pi),
		}
	}
}

// ResetWithSeed changes Seed and resets the game to StateReady.
func (g *Game) ResetWithSeed(seed uint64) {
	if seed == 0 {
		seed = defaultSeed
	}
	g.Seed = seed
	g.Reset()
}

// Score returns the player's current score in metres (distance + bonus).
func (g *Game) Score() int {
	return int(g.Distance) + g.Bonus
}

// SpeedAt returns the horizontal scroll speed (world units/s) at distMeters.
// It increases smoothly and monotonically from BaseSpeed toward MaxSpeed.
func SpeedAt(distMeters float64) float64 {
	if distMeters <= 0 {
		return BaseSpeed
	}
	return BaseSpeed + (MaxSpeed-BaseSpeed)*(distMeters/(distMeters+SpeedHalfDist))
}

// Start transitions from StateReady to StatePlaying with a gentle initial rise.
func (g *Game) Start() {
	if g.State != StateReady {
		return
	}
	g.State = StatePlaying
	g.FishVY = FlapVY * 0.78
	g.FlapAnim = 1.0
}

// Pause freezes active gameplay. No-op unless currently playing.
func (g *Game) Pause() {
	if g.State == StatePlaying {
		g.State = StatePaused
	}
}

// Resume returns from StatePaused to StatePlaying.
func (g *Game) Resume() {
	if g.State == StatePaused {
		g.State = StatePlaying
		g.accum = 0
	}
}

// AdvanceGameOver updates the restart debounce timer while the host's
// render loop is completely idle in StateGameOver (zero-CPU sleep).
func (g *Game) AdvanceGameOver(elapsedSec float64) {
	if g.State != StateGameOver || math.IsNaN(elapsedSec) || math.IsInf(elapsedSec, 0) || elapsedSec <= 0 {
		return
	}
	if elapsedSec > g.GameOverAge {
		g.GameOverAge = elapsedSec
	}
}

// Press applies the one-button action (Space / Up / click / tap):
//   - Ready: starts the run with a gentle rise
//   - Playing: swims upward
//   - Paused: resumes with a gentle rise
//   - GameOver: after RestartCooldown, resets and starts a new run
//
// It reports whether the press changed state or triggered a swim impulse.
func (g *Game) Press() bool {
	switch g.State {
	case StateReady:
		g.Start()
		return true
	case StatePlaying:
		g.FishVY = FlapVY
		g.FlapAnim = 1.0
		return true
	case StatePaused:
		g.State = StatePlaying
		g.accum = 0
		g.FishVY = FlapVY * 0.65
		g.FlapAnim = 1.0
		return true
	case StateGameOver:
		if g.GameOverAge < RestartCooldown {
			return false
		}
		// Advance seed deterministically across replays so repeated runs
		// get fresh obstacle courses while remaining reproducible.
		g.Seed = mix64(g.Seed + 0x9e3779b97f4a7c15)
		if g.Seed == 0 {
			g.Seed = defaultSeed
		}
		g.Reset()
		g.Start()
		return true
	}
	return false
}

// Step advances the game by dt seconds using a fixed 60 Hz timestep.
// It returns the number of physics ticks executed (0 when not playing).
func (g *Game) Step(dt float64) int {
	if math.IsNaN(dt) || math.IsInf(dt, 0) || dt <= 0 {
		return 0
	}
	if dt > MaxStepDT {
		dt = MaxStepDT
	}
	if g.State == StateGameOver {
		if g.GameOverAge < RestartCooldown+1 {
			g.GameOverAge += dt
		}
		return 0
	}
	if g.State != StatePlaying {
		return 0
	}
	g.accum += dt
	ticks := 0
	for g.accum >= FixedDT && ticks < maxSub && g.State == StatePlaying {
		g.accum -= FixedDT
		g.stepFixed()
		ticks++
	}
	if g.accum > FixedDT {
		g.accum = FixedDT
	}
	return ticks
}

func (g *Game) stepFixed() {
	g.TickCount++
	g.Elapsed += FixedDT

	// Fish vertical physics.
	g.FishVY += Gravity * FixedDT
	if g.FishVY > MaxFallVY {
		g.FishVY = MaxFallVY
	}
	g.FishY += g.FishVY * FixedDT

	minY := SurfaceY + FishHitHalfH
	maxY := FloorY - FishHitHalfH
	if g.FishY < minY {
		g.FishY = minY
		if g.FishVY < 0 {
			g.FishVY = 0
		}
	} else if g.FishY > maxY {
		g.FishY = maxY
		if g.FishVY > 0 {
			g.FishVY = 0
		}
	}

	if g.FlapAnim > 0 {
		g.FlapAnim -= FixedDT * 4.5
		if g.FlapAnim < 0 {
			g.FlapAnim = 0
		}
	}
	g.SwimPhase += FixedDT * (6.0 + 4.0*g.FlapAnim)

	// Scroll world and advance speed & score.
	g.Speed = SpeedAt(g.Distance)
	dx := g.Speed * FixedDT
	g.Distance += dx / PixelsPerMeter
	if sc := g.Score(); sc > g.Best {
		g.Best = sc
	}

	// Update decorative background bubbles (skipped under reduced motion).
	if !g.ReducedMotion {
		for i := range g.Ambient {
			ab := &g.Ambient[i]
			ab.X -= dx * 0.25
			ab.Y -= ab.Vy * FixedDT
			ab.Phase += FixedDT * 2.2
			if ab.Y < SurfaceY+4 || ab.X < -6 {
				ab.X = WorldW + g.randRange(0, 40)
				ab.Y = FloorY - g.randRange(2, 30)
				ab.R = g.randRange(1.5, 3.6)
				ab.Vy = g.randRange(10, 24)
			}
		}
	}

	// Update obstacles.
	for i := range g.Obstacles {
		o := &g.Obstacles[i]
		if !o.Active {
			continue
		}
		o.X -= dx * o.SpeedMul
		if o.Kind == ObsJelly {
			o.Phase += o.Freq * FixedDT
			amp := o.Amp
			if g.ReducedMotion {
				amp *= 0.35
			}
			o.Y = o.BaseY + amp*math.Sin(o.Phase)
		}
		if o.X < -48 {
			o.Active = false
		}
	}

	// Update bonus bubbles.
	for i := range g.Bubbles {
		b := &g.Bubbles[i]
		if !b.Active {
			continue
		}
		b.X -= dx * 0.92
		b.Phase += FixedDT * 3.0
		if !g.ReducedMotion {
			b.Y = b.BaseY + 6.0*math.Sin(b.Phase)
		}
		if b.X < -16 {
			b.Active = false
		}
	}

	// Update score popups.
	for i := range g.Popups {
		p := &g.Popups[i]
		if !p.Active {
			continue
		}
		p.Age += FixedDT
		p.Y -= 24.0 * FixedDT
		if p.Age >= 0.75 {
			p.Active = false
		}
	}

	// Spawn new obstacles with fair spacing scaled to current speed.
	g.nextSpawn -= dx
	if g.nextSpawn <= 0 {
		g.spawnObstacle()
		minGap := 155.0 + 0.35*(g.Speed-BaseSpeed)
		maxGap := minGap + 85.0
		g.nextSpawn = g.randRange(minGap, maxGap)
	}

	// Spawn optional bonus bubble pickups in clear water.
	g.nextBubble -= dx
	if g.nextBubble <= 0 {
		g.spawnBubble()
		g.nextBubble = g.randRange(220.0, 360.0)
	}

	// Check pickups and hazard collisions.
	g.collectBubbles()
	if g.hitHazard() {
		g.State = StateGameOver
		g.GameOverAge = 0
		if sc := g.Score(); sc > g.Best {
			g.Best = sc
		}
	}
}

func (g *Game) spawnObstacle() {
	slot := -1
	for i := range g.Obstacles {
		if !g.Obstacles[i].Active {
			slot = i
			break
		}
	}
	if slot < 0 {
		return
	}
	// Pick obstacle kind, avoiding 3 identical kinds in a row.
	kind := ObstacleKind(g.nextUint64() % 3)
	if kind == g.lastKind && g.sameKindRun >= 2 {
		kind = (kind + 1 + ObstacleKind(g.nextUint64()%2)) % 3
	}
	if kind == g.lastKind {
		g.sameKindRun++
	} else {
		g.lastKind = kind
		g.sameKindRun = 1
	}

	spawnX := WorldW + 30.0
	var o Obstacle
	o.Active = true
	o.Kind = kind
	o.X = spawnX
	o.SpeedMul = 1.0

	switch kind {
	case ObsHook:
		// Hook hangs from surface down to Y, leaving at least 82 units below.
		o.Y = g.randRange(52.0, 134.0)
		o.W = 16.0
		o.H = o.Y
	case ObsNet:
		// Net rises from seafloor, leaving at least 90 units above.
		o.W = g.randRange(28.0, 40.0)
		o.H = g.randRange(48.0, 114.0)
		o.Y = WorldH - o.H
	case ObsJelly:
		// Drifting jellyfish bobbing in mid-water.
		o.BaseY = g.randRange(54.0, WorldH-64.0)
		o.Y = o.BaseY
		o.W = 24.0
		o.H = 26.0
		o.Amp = g.randRange(14.0, 22.0)
		o.Phase = g.randRange(0, 2*math.Pi)
		o.Freq = g.randRange(2.1, 3.2)
		o.SpeedMul = g.randRange(0.88, 1.08)
	}
	g.Obstacles[slot] = o
}

func (g *Game) spawnBubble() {
	slot := -1
	for i := range g.Bubbles {
		if !g.Bubbles[i].Active {
			slot = i
			break
		}
	}
	if slot < 0 {
		return
	}
	bx := WorldW + 24.0
	// Try a few heights so bubbles never spawn on top of a nearby obstacle.
	for try := 0; try < 5; try++ {
		by := g.randRange(SurfaceY+26.0, FloorY-26.0)
		if g.bubbleClear(bx, by) {
			g.Bubbles[slot] = Bubble{
				Active: true,
				X:      bx,
				Y:      by,
				BaseY:  by,
				Phase:  g.randRange(0, 2*math.Pi),
				R:      7.0,
			}
			return
		}
	}
}

func (g *Game) bubbleClear(x, y float64) bool {
	for i := range g.Obstacles {
		o := &g.Obstacles[i]
		if !o.Active {
			continue
		}
		if math.Abs(o.X-x) > 46 {
			continue
		}
		switch o.Kind {
		case ObsHook:
			if y <= o.Y+18 {
				return false
			}
		case ObsNet:
			if y >= o.Y-18 {
				return false
			}
		case ObsJelly:
			if math.Abs(o.BaseY-y) < o.Amp+26 {
				return false
			}
		}
	}
	return true
}

func (g *Game) collectBubbles() {
	for i := range g.Bubbles {
		b := &g.Bubbles[i]
		if !b.Active {
			continue
		}
		dx := FishX - b.X
		dy := g.FishY - b.Y
		reach := FishHitHalfW + b.R + 2.0
		if dx*dx+dy*dy <= reach*reach {
			b.Active = false
			g.Bonus += BubbleBonusMeters
			g.BubblesCollected++
			if sc := g.Score(); sc > g.Best {
				g.Best = sc
			}
			g.spawnPopup(b.X, b.Y, BubbleBonusMeters)
		}
	}
}

func (g *Game) spawnPopup(x, y float64, pts int) {
	for i := range g.Popups {
		if !g.Popups[i].Active {
			g.Popups[i] = Popup{Active: true, X: x, Y: y, Points: pts}
			return
		}
	}
}

func (g *Game) hitHazard() bool {
	fx0 := FishX - FishHitHalfW
	fx1 := FishX + FishHitHalfW
	fy0 := g.FishY - FishHitHalfH
	fy1 := g.FishY + FishHitHalfH

	for i := range g.Obstacles {
		o := &g.Obstacles[i]
		if !o.Active {
			continue
		}
		switch o.Kind {
		case ObsHook:
			// Thin fishing line from top.
			if aabbOverlap(fx0, fy0, fx1, fy1, o.X-2.0, 0, o.X+2.0, o.Y-10.0) {
				return true
			}
			// Curved J-hook at the end of the line (bends left from shank at o.X).
			if aabbOverlap(fx0, fy0, fx1, fy1, o.X-8.0, o.Y-11.0, o.X+2.0, o.Y-1.0) {
				return true
			}
		case ObsNet:
			// Inset slightly from rope fringe for fair grazing.
			hw := o.W*0.5 - 3.0
			if hw < 4.0 {
				hw = 4.0
			}
			if aabbOverlap(fx0, fy0, fx1, fy1, o.X-hw, o.Y+3.0, o.X+hw, WorldH) {
				return true
			}
		case ObsJelly:
			// Bell hitbox inset inside the drawn dome, excluding lower tentacle tips.
			if aabbOverlap(fx0, fy0, fx1, fy1, o.X-9.0, o.Y-6.5, o.X+9.0, o.Y+6.0) {
				return true
			}
		}
	}
	return false
}

func aabbOverlap(ax0, ay0, ax1, ay1, bx0, by0, bx1, by1 float64) bool {
	return ax0 < bx1 && ax1 > bx0 && ay0 < by1 && ay1 > by0
}

// xorshift64* PRNG: tiny, fast, deterministic across all architectures.
func (g *Game) nextUint64() uint64 {
	x := g.rng
	if x == 0 {
		x = defaultSeed
	}
	x ^= x >> 12
	x ^= x << 25
	x ^= x >> 27
	g.rng = x
	return x * 2685821657736338717
}

func mix64(z uint64) uint64 {
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

func (g *Game) randUnit() float64 {
	// 53 bits of precision in [0, 1).
	return float64(g.nextUint64()>>11) * (1.0 / (1 << 53))
}

func (g *Game) randRange(lo, hi float64) float64 {
	return lo + g.randUnit()*(hi-lo)
}
