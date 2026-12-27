package deeprun

import (
	"math"
	"unicode/utf8"
)

// ASCII playfield dimensions: fits comfortably in an 80-column terminal
// with a border and status lines.
const (
	ASCIICols = 48
	ASCIIRows = 12
)

// CellKind classifies each ASCII cell for optional terminal styling.
type CellKind uint8

const (
	CellWater CellKind = iota
	CellSurface
	CellFloor
	CellFishBody
	CellFishTail
	CellHook
	CellNet
	CellJelly
	CellBubble
)

// asciiFishRunes is the Ombrine fish glyph (><(((º>), 7 cells wide.
var asciiFishRunes = [7]rune{'>', '<', '(', '(', '(', 'º', '>'}

// ASCIIGrid holds one rendered text-mode frame of Deep run.
// Reuse a single ASCIIGrid across frames to avoid per-frame allocations.
type ASCIIGrid struct {
	Cells [ASCIIRows][ASCIICols]rune
	Kinds [ASCIIRows][ASCIICols]CellKind
	buf   [ASCIIRows * (ASCIICols*4 + 1)]byte
}

// RenderASCII projects g onto out using the canonical ASCII tiles:
// fish ><(((º> , hooks J on | lines, nets #, jellyfish @, bubbles o.
func RenderASCII(g *Game, out *ASCIIGrid) {
	if g == nil || out == nil {
		return
	}
	for r := 0; r < ASCIIRows; r++ {
		for c := 0; c < ASCIICols; c++ {
			out.Cells[r][c] = ' '
			out.Kinds[r][c] = CellWater
		}
	}

	// Subtle water surface waves on row 0.
	waveOff := int(g.Distance*2) % 4
	if g.ReducedMotion {
		waveOff = 0
	}
	for c := 0; c < ASCIICols; c++ {
		if (c+waveOff)%4 == 0 {
			out.Cells[0][c] = '~'
			out.Kinds[0][c] = CellSurface
		}
	}

	toCol := func(x float64) int {
		return int(math.Floor((x / WorldW) * float64(ASCIICols)))
	}
	toRow := func(y float64) int {
		r := int((y / WorldH) * float64(ASCIIRows))
		if r < 0 {
			return 0
		}
		if r >= ASCIIRows {
			return ASCIIRows - 1
		}
		return r
	}

	// Bonus bubbles.
	for i := range g.Bubbles {
		b := &g.Bubbles[i]
		if !b.Active {
			continue
		}
		c, r := toCol(b.X), toRow(b.Y)
		if c >= 0 && c < ASCIICols {
			out.Cells[r][c] = 'o'
			out.Kinds[r][c] = CellBubble
		}
	}

	// Obstacles.
	for i := range g.Obstacles {
		o := &g.Obstacles[i]
		if !o.Active {
			continue
		}
		switch o.Kind {
		case ObsNet:
			c0 := toCol(o.X - o.W*0.5)
			c1 := toCol(o.X + o.W*0.5)
			if c1 <= c0 {
				c1 = c0 + 1
			}
			rTop := toRow(o.Y)
			for r := rTop; r < ASCIIRows; r++ {
				for c := c0; c <= c1; c++ {
					if c >= 0 && c < ASCIICols {
						out.Cells[r][c] = '#'
						out.Kinds[r][c] = CellNet
					}
				}
			}
		case ObsHook:
			c := toCol(o.X)
			if c < 0 || c >= ASCIICols {
				continue
			}
			rEnd := toRow(o.Y)
			for r := 0; r < rEnd; r++ {
				out.Cells[r][c] = '|'
				out.Kinds[r][c] = CellHook
			}
			out.Cells[rEnd][c] = 'J'
			out.Kinds[rEnd][c] = CellHook
		case ObsJelly:
			c := toCol(o.X)
			r := toRow(o.Y)
			if c >= 0 && c < ASCIICols {
				out.Cells[r][c] = '@'
				out.Kinds[r][c] = CellJelly
			}
		}
	}

	// Ombrine fish ><(((º> drawn on top so it always stays readable.
	fc := toCol(FishX) - 3
	fr := toRow(g.FishY)
	for i, ch := range asciiFishRunes {
		c := fc + i
		if c < 0 || c >= ASCIICols {
			continue
		}
		out.Cells[fr][c] = ch
		if i < 2 {
			out.Kinds[fr][c] = CellFishTail
		} else {
			out.Kinds[fr][c] = CellFishBody
		}
	}
}

// Bytes encodes out as UTF-8 lines into out.buf with zero allocations.
func (out *ASCIIGrid) Bytes() []byte {
	n := 0
	for r := 0; r < ASCIIRows; r++ {
		if r > 0 {
			out.buf[n] = '\n'
			n++
		}
		for c := 0; c < ASCIICols; c++ {
			ch := out.Cells[r][c]
			if ch == 0 {
				ch = ' '
			}
			n += utf8.EncodeRune(out.buf[n:], ch)
		}
	}
	return out.buf[:n]
}

// String returns the multiline ASCII frame.
func (out *ASCIIGrid) String() string {
	return string(out.Bytes())
}
