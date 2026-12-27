package text

import (
	"encoding/binary"
	"sort"
	"unicode/utf8"

	"browser/internal/geom"
)

// Orientation controls glyphs inside a clockwise-rotated line. Sideways
// text uses the same shaping and outlines as horizontal text.
type Orientation uint8

const (
	Horizontal Orientation = iota
	VerticalMixed
	VerticalUpright
)

type voClass uint8

const (
	voR voClass = iota
	voU
	voTu
	voTr
)

type voRange struct {
	lo, hi rune
	class  voClass
}

// UAX #50 defaults to R outside the listed ranges.
func verticalOrientation(r rune) voClass {
	i := sort.Search(len(verticalRanges), func(i int) bool { return verticalRanges[i].hi >= r })
	if i < len(verticalRanges) && verticalRanges[i].lo <= r {
		return verticalRanges[i].class
	}
	return voR
}

type verticalMetrics struct {
	advances, origins []byte
	units             float64
}

func readVerticalMetrics(vhea, vmtx, vorg []byte, units float64) verticalMetrics {
	var m verticalMetrics
	if units <= 0 {
		return m
	}
	m.units = units
	if len(vhea) >= 36 {
		n := int(binary.BigEndian.Uint16(vhea[34:]))
		if n <= len(vmtx)/4 {
			m.advances = vmtx[:4*n]
		}
	}
	if len(vorg) >= 8 && int(binary.BigEndian.Uint16(vorg[6:])) <= (len(vorg)-8)/4 {
		m.origins = vorg[:8+4*int(binary.BigEndian.Uint16(vorg[6:]))]
	}
	return m
}

// The last long metric also supplies the advance for all trailing bearings.
func (m verticalMetrics) advance(id GlyphID) float64 {
	if len(m.advances) == 0 {
		return 1
	}
	i := min(int(id)*4, len(m.advances)-4)
	return float64(binary.BigEndian.Uint16(m.advances[i:])) / m.units
}

// CFF fonts can specify a vertical origin independent of the line
// metrics. Otherwise center the face's ascent/descent box in the cell.
func (m verticalMetrics) origin(id GlyphID, fallback float64) float64 {
	if len(m.origins) == 0 {
		return fallback
	}
	records := m.origins[8:]
	n := len(records) / 4
	i := sort.Search(n, func(i int) bool { return binary.BigEndian.Uint16(records[4*i:]) >= uint16(id) })
	v := m.origins[4:]
	if i < n && binary.BigEndian.Uint16(records[4*i:]) == uint16(id) {
		v = records[4*i+2:]
	}
	return float64(int16(binary.BigEndian.Uint16(v))) / m.units
}

// Keep pen positions in logical inline coordinates. Only the ink turns
// back, so line breaking, justification and caret stops share one advance.
func orientGlyphs(gs Glyphs, s string, mode Orientation, center float64) {
	for len(gs) > 0 {
		g := gs[0]
		n := 1
		for n < len(gs) && gs[n].Cluster == g.Cluster {
			n++
		}
		cluster := gs[:n]
		gs = gs[n:]
		if g.Cluster < 0 || g.Cluster >= len(s) {
			continue
		}
		r, _ := utf8.DecodeRuneInString(s[g.Cluster:])
		if mode == VerticalMixed {
			switch verticalOrientation(r) {
			case voR:
				continue
			case voTr:
				if !g.Upright {
					continue
				}
			}
		}
		var vm verticalMetrics
		if sf, ok := baseFace(g.Face).(*sfntFace); ok {
			vm = sf.otState().vertical
		}
		// Rotate attached marks with their base, preserving horizontal GPOS
		// offsets and the original pen distance within the cluster.
		var oldPen, newPen, x, y float64
		for i := range cluster {
			gl := &cluster[i]
			a := vm.advance(gl.ID)
			if i == 0 || gl.Advance != 0 {
				metrics := gl.Face.Metrics()
				y = vm.origin(gl.ID, (a+metrics.Ascent-metrics.Descent)/2) * gl.Size
				x = gl.Face.Advance(gl.ID) * gl.Size / 2
				oldPen, newPen = 0, 0
			}
			gl.Upright = true
			gl.XOffset, gl.YOffset = y+gl.YOffset-newPen, center+x-gl.XOffset-oldPen
			if gl.Advance != 0 {
				oldPen = gl.Advance
				gl.Advance = a * gl.Size
				newPen = gl.Advance
			}
		}
	}
}

func (g Glyph) transform(x, y float64) geom.Matrix {
	m := glyphTransform(g.Face, g.Size, x, y)
	if g.Upright {
		m.A, m.B, m.C, m.D = m.B, -m.A, m.D, -m.C
	}
	return m
}

func (gs Glyphs) hasUpright() bool {
	for i := range gs {
		if gs[i].Upright {
			return true
		}
	}
	return false
}
