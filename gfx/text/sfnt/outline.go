package sfnt

import "math"

// Point is a point in font units, y up.
type Point struct{ X, Y float64 }

// SegmentOp is the operator of an outline segment.
type SegmentOp uint8

const (
	SegMoveTo SegmentOp = iota // Args[0]
	SegLineTo                  // Args[0]
	SegQuadTo                  // Args[0] control, Args[1] end
	SegCubeTo                  // Args[0], Args[1] controls, Args[2] end
)

// Segment is one outline segment. Every contour starts with SegMoveTo and
// is explicitly closed: its last segment ends at the contour's start
// point.
type Segment struct {
	Op   SegmentOp
	Args [3]Point
}

// Buffer holds reusable scratch memory for glyph loading. A Buffer must
// not be used concurrently; the zero value is ready to use.
type Buffer struct {
	segs []Segment

	// glyf
	pts   []glyfPoint
	ends  []int
	stack [MaxCompositeDepth + 1]GlyphID
	comps int

	// CFF
	t2 t2
}

type glyfPoint struct {
	x, y float64
	on   bool
}

// LoadGlyph returns the outline of glyph g in font units (y up). The
// returned slice is owned by b and valid until b's next use. Glyphs
// without outlines (spaces, bitmap-only fonts) return an empty slice.
// TrueType instructions are never executed (see the package comment).
func (f *Font) LoadGlyph(b *Buffer, g GlyphID) ([]Segment, error) {
	return f.LoadGlyphVar(b, g, nil)
}

// LoadGlyphVar is LoadGlyph for a CFF2 variable font instance at the
// normalized coordinates coords (one per fvar axis). Other outline formats
// ignore coords (glyf variations are applied by gfx/text/otvar).
func (f *Font) LoadGlyphVar(b *Buffer, g GlyphID, coords []float64) ([]Segment, error) {
	return f.loadOutline(b, g, coords, false)
}

// LoadGlyphRaw is LoadGlyph without the CFF FontMatrix. PDF applies
// that matrix itself to both outlines and advances of bare CFF fonts.
func (f *Font) LoadGlyphRaw(b *Buffer, g GlyphID) ([]Segment, error) {
	return f.loadOutline(b, g, nil, true)
}

func (f *Font) loadOutline(b *Buffer, g GlyphID, coords []float64, raw bool) (segs []Segment, err error) {
	if b == nil {
		b = &Buffer{}
	}
	b.segs = b.segs[:0]
	if int(g) >= f.numGlyphs {
		return nil, ErrNotFound
	}
	switch f.format {
	case OutlineGlyf:
		err = f.loadGlyf(b, g)
	case OutlineCFF, OutlineCFF2:
		err = f.cff.loadGlyph(b, g, coords)
		if err == nil && !raw {
			err = b.transformCFF(float64(f.head.UnitsPerEm))
		}
	}
	if err != nil {
		b.segs = b.segs[:0]
		return nil, err
	}
	return b.segs, nil
}

// pathPoint returns the number of points a segment carries.
func (op SegmentOp) points() int {
	switch op {
	case SegQuadTo:
		return 2
	case SegCubeTo:
		return 3
	}
	return 1
}

// Bounds returns the bounding box of the segments' points (control points
// included), or ok=false for an empty outline.
func Bounds(segs []Segment) (xMin, yMin, xMax, yMax float64, ok bool) {
	xMin, yMin = math.Inf(1), math.Inf(1)
	xMax, yMax = math.Inf(-1), math.Inf(-1)
	for _, s := range segs {
		for _, p := range s.Args[:s.Op.points()] {
			xMin, xMax = math.Min(xMin, p.X), math.Max(xMax, p.X)
			yMin, yMax = math.Min(yMin, p.Y), math.Max(yMax, p.Y)
		}
	}
	if len(segs) == 0 {
		return 0, 0, 0, 0, false
	}
	return xMin, yMin, xMax, yMax, true
}

// Transform absolute points after charstring execution, including seac
// offsets. OpenType metrics are already in head units.
func (b *Buffer) transformCFF(upem float64) error {
	m := b.t2.fd.matrix
	if m.A*upem == 1 && m.D*upem == 1 && m.B == 0 && m.C == 0 && m.E == 0 && m.F == 0 {
		return nil
	}
	for i := range b.segs {
		s := &b.segs[i]
		for j := range s.Args[:s.Op.points()] {
			p := &s.Args[j]
			p.X, p.Y = (m.A*p.X+m.C*p.Y+m.E)*upem, (m.B*p.X+m.D*p.Y+m.F)*upem
			if !finite(p.X) || !finite(p.Y) {
				return ErrFormat
			}
		}
	}
	return nil
}
