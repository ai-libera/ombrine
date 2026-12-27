package deeprun

import (
	"image"
	"image/color"
	"math"
	"sync"
)

// Ombrine logo palette and underwater hazard colors.
var (
	colWaterTop   = color.NRGBA{R: 0x17, G: 0x3B, B: 0x57, A: 0xFF} // sunlit ink surface
	colWaterMid   = color.NRGBA{R: 0x10, G: 0x2B, B: 0x40, A: 0xFF} // logo ink #102B40
	colWaterDeep  = color.NRGBA{R: 0x0A, G: 0x1E, B: 0x2E, A: 0xFF} // deep water floor
	colWave       = color.NRGBA{R: 0x28, G: 0x5E, B: 0x82, A: 0xB0}
	colFloor      = color.NRGBA{R: 0x08, G: 0x17, B: 0x24, A: 0xFF}
	colFloorRidge = color.NRGBA{R: 0x15, G: 0x36, B: 0x50, A: 0xFF}

	colFishBody  = color.NRGBA{R: 0x85, G: 0xE6, B: 0xD0, A: 0xFF} // logo sea-glass #85E6D0
	colFishSheen = color.NRGBA{R: 0xB0, G: 0xF5, B: 0xE6, A: 0xFF}
	colFishFin   = color.NRGBA{R: 0x5D, G: 0xC8, B: 0xB1, A: 0xFF}
	colFishTail  = color.NRGBA{R: 0xFF, G: 0xB5, B: 0x77, A: 0xFF} // logo copper #FFB577
	colFishTail2 = color.NRGBA{R: 0xE2, G: 0x93, B: 0x52, A: 0xFF}
	colFishEye   = color.NRGBA{R: 0x10, G: 0x2B, B: 0x40, A: 0xFF} // ink eye
	colWhite     = color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF}

	colLine      = color.NRGBA{R: 0x89, G: 0xAC, B: 0xC2, A: 0xC8}
	colHook      = color.NRGBA{R: 0xDB, G: 0xE6, B: 0xEE, A: 0xFF}
	colHookShade = color.NRGBA{R: 0x99, G: 0xAE, B: 0xBC, A: 0xFF}

	colNetBack  = color.NRGBA{R: 0x08, G: 0x18, B: 0x26, A: 0xB0}
	colNetRope  = color.NRGBA{R: 0xC7, G: 0x9E, B: 0x6B, A: 0xFF}
	colNetMesh  = color.NRGBA{R: 0x9A, G: 0x76, B: 0x4C, A: 0xE0}
	colNetFloat = color.NRGBA{R: 0xFF, G: 0xB5, B: 0x77, A: 0xFF}

	colJellyBell   = color.NRGBA{R: 0xE4, G: 0x98, B: 0xD7, A: 0xE6}
	colJellyGlow   = color.NRGBA{R: 0xF8, G: 0xD2, B: 0xF2, A: 0xEE}
	colJellyThread = color.NRGBA{R: 0xC7, G: 0x76, B: 0xBA, A: 0xC8}

	colBubbleFill = color.NRGBA{R: 0x85, G: 0xE6, B: 0xD0, A: 0x58}
	colBubbleRing = color.NRGBA{R: 0xC8, G: 0xFA, B: 0xEF, A: 0xE8}
	colAmbient    = color.NRGBA{R: 0x85, G: 0xE6, B: 0xD0, A: 0x48}
	colDimOverlay = color.NRGBA{R: 0x08, G: 0x18, B: 0x26, A: 0x78}
)

var (
	waterBGOnce sync.Once
	waterBGRows *[CanvasH][CanvasW * 4]byte
)

func sharedWaterBG() *[CanvasH][CanvasW * 4]byte {
	waterBGOnce.Do(func() {
		bg := new([CanvasH][CanvasW * 4]byte)
		for y := 0; y < CanvasH; y++ {
			t := float64(y) / float64(CanvasH-1)
			var c color.NRGBA
			if t < 0.35 {
				c = lerpNRGBA(colWaterTop, colWaterMid, t/0.35)
			} else {
				c = lerpNRGBA(colWaterMid, colWaterDeep, (t-0.35)/0.65)
			}
			row := bg[y][:]
			for x := 0; x < CanvasW; x++ {
				off := x * 4
				row[off] = c.R
				row[off+1] = c.G
				row[off+2] = c.B
				row[off+3] = 0xFF
			}
		}
		waterBGRows = bg
	})
	return waterBGRows
}

// Renderer paints a Game onto a premultiplied *image.RGBA (CanvasW x CanvasH)
// with zero heap allocations per frame in steady state.
type Renderer struct {
	bg *[CanvasH][CanvasW * 4]byte
}

// NewRenderer returns a Renderer backed by the shared static water gradient.
func NewRenderer() *Renderer {
	return &Renderer{bg: sharedWaterBG()}
}

// Render paints g into dst. dst must be at least CanvasW x CanvasH;
// nothing is allocated during Render.
func (r *Renderer) Render(dst *image.RGBA, g *Game) {
	if dst == nil || g == nil {
		return
	}
	if dst.Rect.Dx() != CanvasW || dst.Rect.Dy() != CanvasH {
		return
	}
	bg := r.bg
	if bg == nil {
		bg = sharedWaterBG()
	}

	// 1. Copy precomputed ink-water depth gradient.
	for y := 0; y < CanvasH; y++ {
		copy(dst.Pix[y*dst.Stride:y*dst.Stride+CanvasW*4], bg[y][:])
	}

	// 2. Subtle surface wave & seafloor ridge.
	scroll := g.Distance * PixelsPerMeter
	if g.ReducedMotion {
		scroll = 0
	}
	r.drawSurface(dst, scroll)
	r.drawFloor(dst, scroll)

	// 3. Ambient rising bubbles (skipped under reduced motion).
	if !g.ReducedMotion {
		for i := range g.Ambient {
			ab := &g.Ambient[i]
			wobble := math.Sin(ab.Phase) * 2.0
			fillCircle(dst, ab.X+wobble, ab.Y, ab.R, colAmbient)
		}
	}

	// 4. Bonus bubble pickups.
	for i := range g.Bubbles {
		b := &g.Bubbles[i]
		if !b.Active {
			continue
		}
		drawPickupBubble(dst, b.X, b.Y, b.R)
	}

	// 5. Obstacles: nets, hooks, jellyfish.
	for i := range g.Obstacles {
		o := &g.Obstacles[i]
		if !o.Active {
			continue
		}
		switch o.Kind {
		case ObsNet:
			drawNet(dst, o.X, o.Y, o.W, o.H)
		case ObsHook:
			drawHook(dst, o.X, o.Y)
		case ObsJelly:
			drawJelly(dst, o.X, o.Y, o.Phase, g.ReducedMotion)
		}
	}

	// 6. The Ombrine fish.
	drawFish(dst, FishX, g.FishY, g.FishVY, g.SwimPhase, g.State == StateGameOver)

	// 7. Floating "+15" popups for collected bubbles.
	for i := range g.Popups {
		p := &g.Popups[i]
		if !p.Active {
			continue
		}
		alpha := uint8(255.0 * (1.0 - p.Age/0.75))
		c := color.NRGBA{R: colFishTail.R, G: colFishTail.G, B: colFishTail.B, A: alpha}
		drawPlusNumber(dst, int(p.X)-10, int(p.Y)-4, p.Points, c)
	}

	// 8. Slight dim when paused or game over so the DOM overlay reads crisply.
	if g.State == StatePaused || g.State == StateGameOver {
		fillRect(dst, 0, 0, CanvasW, CanvasH, colDimOverlay)
	}

	// 9. Language-neutral numeric HUD (score in metres + copper diamond best).
	drawHUD(dst, g.Score(), g.Best)
}

func (r *Renderer) drawSurface(dst *image.RGBA, scroll float64) {
	for x := 0; x < CanvasW; x++ {
		wy := 7.0 + 2.0*math.Sin((float64(x)+scroll*0.35)*0.045)
		yi := int(wy)
		blendPixel(dst, x, yi, colWave)
		blendPixel(dst, x, yi+1, color.NRGBA{R: colWave.R, G: colWave.G, B: colWave.B, A: colWave.A / 2})
	}
}

func (r *Renderer) drawFloor(dst *image.RGBA, scroll float64) {
	for x := 0; x < CanvasW; x++ {
		fy := int(FloorY + 2.5*math.Sin((float64(x)+scroll*0.5)*0.032))
		if fy < CanvasH-16 {
			fy = CanvasH - 16
		}
		if fy >= CanvasH {
			fy = CanvasH - 1
		}
		blendPixel(dst, x, fy, colFloorRidge)
		blendPixel(dst, x, fy+1, colFloorRidge)
		for y := fy + 2; y < CanvasH; y++ {
			setOpaque(dst, x, y, colFloor)
		}
	}
}

func drawFish(dst *image.RGBA, cx, cy, vy, swimPhase float64, crashed bool) {
	// Gentle pitch angle from vertical velocity, clamped for readability.
	angle := math.Atan2(vy, 240.0)
	if angle > 0.45 {
		angle = 0.45
	} else if angle < -0.45 {
		angle = -0.45
	}
	if crashed {
		angle = 0.55
	}
	cosA, sinA := math.Cos(angle), math.Sin(angle)
	tailWag := math.Sin(swimPhase) * 2.4

	toWorld := func(lx, ly float64) (float64, float64) {
		return cx + lx*cosA - ly*sinA, cy + lx*sinA + ly*cosA
	}

	// Copper forked tail (logo palette #FFB577).
	tx0, ty0 := toWorld(-11.0, 0.0)
	tx1, ty1 := toWorld(-21.0, -7.5+tailWag)
	tx2, ty2 := toWorld(-16.5, tailWag*0.5)
	tx3, ty3 := toWorld(-21.0, 7.5+tailWag)
	fillTri(dst, tx0, ty0, tx1, ty1, tx2, ty2, colFishTail)
	fillTri(dst, tx0, ty0, tx2, ty2, tx3, ty3, colFishTail2)

	// Dorsal fin.
	dx0, dy0 := toWorld(-4.0, -6.5)
	dx1, dy1 := toWorld(4.0, -11.0)
	dx2, dy2 := toWorld(7.0, -5.5)
	fillTri(dst, dx0, dy0, dx1, dy1, dx2, dy2, colFishFin)

	// Ventral fin.
	vx0, vy0 := toWorld(-5.0, 5.5)
	vx1, vy1 := toWorld(-1.0, 10.0)
	vx2, vy2 := toWorld(3.0, 5.5)
	fillTri(dst, vx0, vy0, vx1, vy1, vx2, vy2, colFishFin)

	// Sea-glass streamlined fish body (#85E6D0) via rotated ellipse.
	fillRotEllipse(dst, cx+1.0*cosA, cy+1.0*sinA, 14.5, 7.8, cosA, sinA, colFishBody)

	// Upper highlight sheen along back.
	sx, sy := toWorld(2.5, -2.5)
	fillRotEllipse(dst, sx, sy, 8.5, 2.5, cosA, sinA, colFishSheen)

	// Ink eye (#102B40) + tiny white glint (or X-like tilt when crashed).
	ex, ey := toWorld(8.5, -1.8)
	fillCircle(dst, ex, ey, 2.3, colFishEye)
	if !crashed {
		gx, gy := toWorld(9.2, -2.4)
		fillCircle(dst, gx, gy, 0.85, colWhite)
	}
}

func drawHook(dst *image.RGBA, x, bottomY float64) {
	xi := int(math.Round(x))
	topHook := int(math.Round(bottomY)) - 13
	if topHook < 0 {
		topHook = 0
	}
	// Taut fishing line from the surface down to the hook shank.
	for y := 0; y <= topHook; y++ {
		blendPixel(dst, xi, y, colLine)
	}
	// Eye ring at top of hook shank.
	strokeCircle(dst, x, float64(topHook), 2.3, 1.1, colHook)
	// Vertical shank.
	drawCapsule(dst, x, float64(topHook)+2.0, x, bottomY-5.5, 1.35, colHook)
	// Curved J-bend (bottom semicircle opening left, barb pointing up-left).
	cx, cy, rad := x-4.5, bottomY-5.5, 4.5
	for i := 0; i < 14; i++ {
		a0 := float64(i) * (math.Pi / 14.0)
		a1 := float64(i+1) * (math.Pi / 14.0)
		x0 := cx + rad*math.Cos(a0)
		y0 := cy + rad*math.Sin(a0)
		x1 := cx + rad*math.Cos(a1)
		y1 := cy + rad*math.Sin(a1)
		drawCapsule(dst, x0, y0, x1, y1, 1.35, colHook)
	}
	// Hook point + sharp barb.
	drawCapsule(dst, cx-rad, cy, cx-rad-0.5, cy-4.0, 1.25, colHook)
	drawCapsule(dst, cx-rad-0.5, cy-4.0, cx-rad+2.5, cy-1.5, 1.0, colHookShade)
}

func drawNet(dst *image.RGBA, cx, topY, w, h float64) {
	x0 := int(math.Round(cx - w*0.5))
	x1 := int(math.Round(cx + w*0.5))
	y0 := int(math.Round(topY))
	y1 := CanvasH
	if y0 < 0 {
		y0 = 0
	}

	// Translucent dark backdrop so the woven rope mesh pops against water.
	fillRect(dst, x0, y0, x1, y1, colNetBack)

	// Diagonal woven diamond mesh.
	const spacing = 10
	for y := y0; y < y1; y++ {
		dy := y - y0
		for x := x0; x < x1; x++ {
			dx := x - x0
			if (dx+dy)%spacing == 0 || (dx-dy+spacing*100)%spacing == 0 {
				blendPixel(dst, x, y, colNetMesh)
			}
		}
	}

	// Rope border on left, right, and top headline.
	fillRect(dst, x0, y0, x0+2, y1, colNetRope)
	fillRect(dst, x1-2, y0, x1, y1, colNetRope)
	fillRect(dst, x0, y0, x1, y0+3, colNetRope)

	// Copper cork floats along the top rope.
	fillCircle(dst, float64(x0+4), float64(y0+1), 2.8, colNetFloat)
	fillCircle(dst, cx, float64(y0+1), 2.8, colNetFloat)
	fillCircle(dst, float64(x1-4), float64(y0+1), 2.8, colNetFloat)
}

func drawJelly(dst *image.RGBA, cx, cy, phase float64, reduced bool) {
	// Dangling sinusoidal tentacles below the bell.
	const numTentacles = 4
	for t := 0; t < numTentacles; t++ {
		txBase := cx - 7.5 + float64(t)*5.0
		for step := 0; step < 14; step++ {
			s := float64(step)
			sway := 0.0
			if !reduced {
				sway = math.Sin(phase*1.6+s*0.45+float64(t)*1.1) * (1.2 + s*0.14)
			}
			blendPixel(dst, int(math.Round(txBase+sway)), int(math.Round(cy+5.0+s)), colJellyThread)
			blendPixel(dst, int(math.Round(txBase+sway))+1, int(math.Round(cy+5.0+s)), color.NRGBA{
				R: colJellyThread.R, G: colJellyThread.G, B: colJellyThread.B, A: colJellyThread.A / 2,
			})
		}
	}

	// Translucent dome bell (upper half of an ellipse).
	rx, ry := 11.5, 10.0
	x0 := max(0, int(math.Floor(cx-rx-1)))
	x1 := min(CanvasW-1, int(math.Ceil(cx+rx+1)))
	y0 := max(0, int(math.Floor(cy-ry-1)))
	y1 := min(CanvasH-1, int(math.Ceil(cy+5)))
	for y := y0; y <= y1; y++ {
		dy := (float64(y) - (cy + 3.0)) / ry
		if dy > 0.25 {
			continue
		}
		for x := x0; x <= x1; x++ {
			dx := (float64(x) - cx) / rx
			d2 := dx*dx + dy*dy
			if d2 <= 1.0 {
				edge := 1.0 - math.Sqrt(d2)
				a := colJellyBell.A
				if edge < 0.12 {
					a = uint8(float64(a) * (edge / 0.12))
				}
				blendPixel(dst, x, y, color.NRGBA{R: colJellyBell.R, G: colJellyBell.G, B: colJellyBell.B, A: a})
			}
		}
	}
	// Bioluminescent highlight spots on the bell.
	fillCircle(dst, cx-3.5, cy-2.5, 2.2, colJellyGlow)
	fillCircle(dst, cx+2.5, cy-3.5, 1.5, colJellyGlow)
}

func drawPickupBubble(dst *image.RGBA, cx, cy, r float64) {
	fillCircle(dst, cx, cy, r, colBubbleFill)
	strokeCircle(dst, cx, cy, r, 1.2, colBubbleRing)
	fillCircle(dst, cx-r*0.35, cy-r*0.35, 1.4, colWhite)
}

// Language-neutral HUD: current score ("123 m") in sea-glass and best
// score (copper diamond + "456 m") in the top-right corner.
func drawHUD(dst *image.RGBA, score, best int) {
	x := CanvasW - 12
	y := 12

	// Current score on the right.
	wScore := measureMeters(score)
	x -= wScore
	drawMeters(dst, x, y, score, colFishBody)

	// Best score to its left when > 0, prefixed by a tiny copper diamond.
	if best > 0 {
		wBest := measureMeters(best)
		x -= 14 + wBest
		drawDiamond(dst, x-9, y+3, 3, colFishTail)
		drawMeters(dst, x, y, best, colFishTail)
	}
}

func drawDiamond(dst *image.RGBA, cx, cy, r int, c color.NRGBA) {
	for dy := -r; dy <= r; dy++ {
		span := r - absInt(dy)
		for dx := -span; dx <= span; dx++ {
			blendPixel(dst, cx+dx, cy+dy, c)
		}
	}
}

// 5x7 pixel glyphs for digits '0'..'9', '+', and 'm' (zero allocations).
var glyphs5x7 = [12][7]uint8{
	// 0
	{0b01110, 0b10001, 0b10011, 0b10101, 0b11001, 0b10001, 0b01110},
	// 1
	{0b00100, 0b01100, 0b00100, 0b00100, 0b00100, 0b00100, 0b01110},
	// 2
	{0b01110, 0b10001, 0b00001, 0b00110, 0b01000, 0b10000, 0b11111},
	// 3
	{0b11110, 0b00001, 0b00001, 0b01110, 0b00001, 0b00001, 0b11110},
	// 4
	{0b00010, 0b00110, 0b01010, 0b10010, 0b11111, 0b00010, 0b00010},
	// 5
	{0b11111, 0b10000, 0b11110, 0b00001, 0b00001, 0b10001, 0b01110},
	// 6
	{0b01110, 0b10000, 0b11110, 0b10001, 0b10001, 0b10001, 0b01110},
	// 7
	{0b11111, 0b00001, 0b00010, 0b00100, 0b01000, 0b01000, 0b01000},
	// 8
	{0b01110, 0b10001, 0b10001, 0b01110, 0b10001, 0b10001, 0b01110},
	// 9
	{0b01110, 0b10001, 0b10001, 0b01111, 0b00001, 0b00001, 0b01110},
	// 10: '+'
	{0b00000, 0b00100, 0b00100, 0b11111, 0b00100, 0b00100, 0b00000},
	// 11: 'm'
	{0b00000, 0b00000, 0b11010, 0b10101, 0b10101, 0b10101, 0b10101},
}

func digitCount(n int) int {
	if n < 0 {
		n = 0
	}
	if n < 10 {
		return 1
	}
	d := 0
	for n > 0 {
		d++
		n /= 10
	}
	return d
}

func measureMeters(n int) int {
	return digitCount(n)*6 + 2 + 5
}

func drawMeters(dst *image.RGBA, x, y, n int, c color.NRGBA) {
	if n < 0 {
		n = 0
	}
	var buf [12]int
	k := 0
	if n == 0 {
		buf[0] = 0
		k = 1
	} else {
		for n > 0 && k < len(buf) {
			buf[k] = n % 10
			n /= 10
			k++
		}
	}
	for i := k - 1; i >= 0; i-- {
		drawGlyph(dst, x, y, buf[i], c)
		x += 6
	}
	x += 2
	drawGlyph(dst, x, y, 11, c) // 'm'
}

func drawPlusNumber(dst *image.RGBA, x, y, n int, c color.NRGBA) {
	drawGlyph(dst, x, y, 10, c) // '+'
	x += 6
	drawMeters(dst, x, y, n, c)
}

func drawGlyph(dst *image.RGBA, x, y, idx int, c color.NRGBA) {
	g := glyphs5x7[idx]
	for row := 0; row < 7; row++ {
		bits := g[row]
		for col := 0; col < 5; col++ {
			if bits&(1<<(4-col)) != 0 {
				blendPixel(dst, x+col, y+row, c)
			}
		}
	}
}

// ---- Low-level zero-alloc drawing primitives ----

func lerpNRGBA(a, b color.NRGBA, t float64) color.NRGBA {
	if t <= 0 {
		return a
	}
	if t >= 1 {
		return b
	}
	return color.NRGBA{
		R: uint8(float64(a.R) + (float64(b.R)-float64(a.R))*t + 0.5),
		G: uint8(float64(a.G) + (float64(b.G)-float64(a.G))*t + 0.5),
		B: uint8(float64(a.B) + (float64(b.B)-float64(a.B))*t + 0.5),
		A: uint8(float64(a.A) + (float64(b.A)-float64(a.A))*t + 0.5),
	}
}

func setOpaque(dst *image.RGBA, x, y int, c color.NRGBA) {
	if x < 0 || y < 0 || x >= CanvasW || y >= CanvasH {
		return
	}
	off := y*dst.Stride + x*4
	dst.Pix[off] = c.R
	dst.Pix[off+1] = c.G
	dst.Pix[off+2] = c.B
	dst.Pix[off+3] = 0xFF
}

func blendPixel(dst *image.RGBA, x, y int, c color.NRGBA) {
	if x < 0 || y < 0 || x >= CanvasW || y >= CanvasH || c.A == 0 {
		return
	}
	off := y*dst.Stride + x*4
	if c.A == 0xFF {
		dst.Pix[off] = c.R
		dst.Pix[off+1] = c.G
		dst.Pix[off+2] = c.B
		dst.Pix[off+3] = 0xFF
		return
	}
	sa := uint32(c.A)
	inv := 255 - sa
	dst.Pix[off] = uint8((uint32(c.R)*sa + uint32(dst.Pix[off])*inv + 127) / 255)
	dst.Pix[off+1] = uint8((uint32(c.G)*sa + uint32(dst.Pix[off+1])*inv + 127) / 255)
	dst.Pix[off+2] = uint8((uint32(c.B)*sa + uint32(dst.Pix[off+2])*inv + 127) / 255)
	dst.Pix[off+3] = 0xFF
}

func fillRect(dst *image.RGBA, x0, y0, x1, y1 int, c color.NRGBA) {
	if x0 < 0 {
		x0 = 0
	}
	if y0 < 0 {
		y0 = 0
	}
	if x1 > CanvasW {
		x1 = CanvasW
	}
	if y1 > CanvasH {
		y1 = CanvasH
	}
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			blendPixel(dst, x, y, c)
		}
	}
}

func fillCircle(dst *image.RGBA, cx, cy, r float64, c color.NRGBA) {
	if r <= 0 {
		return
	}
	x0 := max(0, int(math.Floor(cx-r-1)))
	x1 := min(CanvasW-1, int(math.Ceil(cx+r+1)))
	y0 := max(0, int(math.Floor(cy-r-1)))
	y1 := min(CanvasH-1, int(math.Ceil(cy+r+1)))
	for y := y0; y <= y1; y++ {
		dy := float64(y) + 0.5 - cy
		for x := x0; x <= x1; x++ {
			dx := float64(x) + 0.5 - cx
			d := math.Hypot(dx, dy) - r
			if d < 0.5 {
				cov := 0.5 - d
				if cov > 1 {
					cov = 1
				}
				blendPixel(dst, x, y, color.NRGBA{R: c.R, G: c.G, B: c.B, A: uint8(float64(c.A) * cov)})
			}
		}
	}
}

func strokeCircle(dst *image.RGBA, cx, cy, r, halfW float64, c color.NRGBA) {
	outer := r + halfW + 1
	x0 := max(0, int(math.Floor(cx-outer)))
	x1 := min(CanvasW-1, int(math.Ceil(cx+outer)))
	y0 := max(0, int(math.Floor(cy-outer)))
	y1 := min(CanvasH-1, int(math.Ceil(cy+outer)))
	for y := y0; y <= y1; y++ {
		dy := float64(y) + 0.5 - cy
		for x := x0; x <= x1; x++ {
			dx := float64(x) + 0.5 - cx
			d := math.Abs(math.Hypot(dx, dy)-r) - halfW
			if d < 0.5 {
				cov := 0.5 - d
				if cov > 1 {
					cov = 1
				}
				blendPixel(dst, x, y, color.NRGBA{R: c.R, G: c.G, B: c.B, A: uint8(float64(c.A) * cov)})
			}
		}
	}
}

func fillRotEllipse(dst *image.RGBA, cx, cy, rx, ry, cosA, sinA float64, c color.NRGBA) {
	pad := math.Max(rx, ry) + 2
	x0 := max(0, int(math.Floor(cx-pad)))
	x1 := min(CanvasW-1, int(math.Ceil(cx+pad)))
	y0 := max(0, int(math.Floor(cy-pad)))
	y1 := min(CanvasH-1, int(math.Ceil(cy+pad)))
	invRx, invRy := 1.0/rx, 1.0/ry
	scale := math.Min(rx, ry)
	for y := y0; y <= y1; y++ {
		wy := float64(y) + 0.5 - cy
		for x := x0; x <= x1; x++ {
			wx := float64(x) + 0.5 - cx
			lx := (wx*cosA + wy*sinA) * invRx
			ly := (-wx*sinA + wy*cosA) * invRy
			d := (math.Hypot(lx, ly) - 1.0) * scale
			if d < 0.5 {
				cov := 0.5 - d
				if cov > 1 {
					cov = 1
				}
				blendPixel(dst, x, y, color.NRGBA{R: c.R, G: c.G, B: c.B, A: uint8(float64(c.A) * cov)})
			}
		}
	}
}

func fillTri(dst *image.RGBA, x0, y0, x1, y1, x2, y2 float64, c color.NRGBA) {
	minX := max(0, int(math.Floor(math.Min(x0, math.Min(x1, x2))))-1)
	maxX := min(CanvasW-1, int(math.Ceil(math.Max(x0, math.Max(x1, x2))))+1)
	minY := max(0, int(math.Floor(math.Min(y0, math.Min(y1, y2))))-1)
	maxY := min(CanvasH-1, int(math.Ceil(math.Max(y0, math.Max(y1, y2))))+1)

	area := (x1-x0)*(y2-y0) - (y1-y0)*(x2-x0)
	if math.Abs(area) < 1e-6 {
		return
	}
	sign := 1.0
	if area < 0 {
		sign = -1.0
	}
	e0Len := math.Hypot(x1-x0, y1-y0)
	e1Len := math.Hypot(x2-x1, y2-y1)
	e2Len := math.Hypot(x0-x2, y0-y2)
	if e0Len < 1e-6 || e1Len < 1e-6 || e2Len < 1e-6 {
		return
	}
	for y := minY; y <= maxY; y++ {
		py := float64(y) + 0.5
		for x := minX; x <= maxX; x++ {
			px := float64(x) + 0.5
			d0 := sign * ((x1-x0)*(py-y0) - (y1-y0)*(px-x0)) / e0Len
			d1 := sign * ((x2-x1)*(py-y1) - (y2-y1)*(px-x1)) / e1Len
			d2 := sign * ((x0-x2)*(py-y2) - (y0-y2)*(px-x2)) / e2Len
			d := math.Min(d0, math.Min(d1, d2))
			if d > -0.5 {
				cov := d + 0.5
				if cov > 1 {
					cov = 1
				}
				blendPixel(dst, x, y, color.NRGBA{R: c.R, G: c.G, B: c.B, A: uint8(float64(c.A) * cov)})
			}
		}
	}
}

func drawCapsule(dst *image.RGBA, x0, y0, x1, y1, r float64, c color.NRGBA) {
	pad := r + 1.5
	minX := max(0, int(math.Floor(math.Min(x0, x1)-pad)))
	maxX := min(CanvasW-1, int(math.Ceil(math.Max(x0, x1)+pad)))
	minY := max(0, int(math.Floor(math.Min(y0, y1)-pad)))
	maxY := min(CanvasH-1, int(math.Ceil(math.Max(y0, y1)+pad)))
	vx, vy := x1-x0, y1-y0
	v2 := vx*vx + vy*vy
	for y := minY; y <= maxY; y++ {
		py := float64(y) + 0.5
		for x := minX; x <= maxX; x++ {
			px := float64(x) + 0.5
			t := 0.0
			if v2 > 1e-9 {
				t = ((px-x0)*vx + (py-y0)*vy) / v2
				if t < 0 {
					t = 0
				} else if t > 1 {
					t = 1
				}
			}
			d := math.Hypot(px-(x0+t*vx), py-(y0+t*vy)) - r
			if d < 0.5 {
				cov := 0.5 - d
				if cov > 1 {
					cov = 1
				}
				blendPixel(dst, x, y, color.NRGBA{R: c.R, G: c.G, B: c.B, A: uint8(float64(c.A) * cov)})
			}
		}
	}
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
