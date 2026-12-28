package text

import (
	"sync"

	"browser/gfx"
	"browser/internal/geom"
)

// PackedGlyphs is the compact glyph storage layout keeps for shaped runs:
// every glyph of a layout page or line box used to be a text.Glyph (80
// bytes: a Face interface, a float64 size, an int cluster and five
// float64s). Layout only needs the face and size to draw, the offsets of
// marks and the advance; keeping them per run and clipping the offsets to
// float32 makes a glyph 32 bytes, 40% of the old size.
//
// Glyph.Y is not kept: the shapers never set it (shaped runs sit on the
// baseline; marks move through XOffset/YOffset), so Pack drops it.
//
// PackedGlyphs are only ever read by layout's drawing wrappers below: the
// public Shape/Glyphs API is unchanged.
type PackedGlyph struct {
	X       float64
	Advance float64
	// Cluster is Glyph.Cluster, a byte offset into the shaped text;
	// Pack clamps it to int32 (texts that long are never shaped whole).
	Cluster int32
	// Mark attachment offsets are pixels relative to the glyph's pen;
	// float32 keeps sub-micropixel precision while saving 8 bytes per
	// glyph (almost all glyphs have zero offsets).
	XOffset float32
	YOffset float32
	ID      GlyphID
	// font is the index into the run's GlyphFonts table, which also holds
	// the upright flag of vertical text; packedFontOverflow marks a glyph
	// whose font did not fit in the table.
	font uint16
}

const (
	// packedFontOverflow is never a valid table index: it resolves to no
	// face, size 0 and not upright, so a glyph whose font did not fit is
	// skipped when drawn (its advance still counts) instead of being drawn
	// with another run font.
	packedFontOverflow = ^uint16(0)
	// maxGlyphFonts bounds a GlyphFonts table to the indexes below
	// packedFontOverflow. A run gets one entry per face, size and
	// orientation it uses, far below this.
	maxGlyphFonts = int(packedFontOverflow)
)

// FontIndex returns g's index into the GlyphFonts table of its run.
func (g PackedGlyph) FontIndex() uint16 { return g.font }

// UprightOf reports whether g is an upright glyph of vertical text
// (Glyph.Upright), using the run's font table.
func (g PackedGlyph) UprightOf(t *GlyphFonts) bool {
	if t == nil || int(g.font) >= len(t.list) {
		return false
	}
	return t.list[g.font].Upright
}

// clampCluster converts a Glyph.Cluster byte offset to PackedGlyph's
// int32, saturating out-of-range values.
func clampCluster(c int) int32 {
	const lo, hi = -1 << 31, 1<<31 - 1
	if c < lo {
		return lo
	}
	if c > hi {
		return hi
	}
	return int32(c)
}

// PackedGlyphs is a run of PackedGlyphs.
type PackedGlyphs []PackedGlyph

// GlyphFont is the face, size and orientation a run's glyphs share.
type GlyphFont struct {
	Face    Face
	Size    float64
	Upright bool
}

// GlyphFonts maps the Font index of PackedGlyphs to a face, size and
// orientation. A run normally has one entry; font fallback and synthesized
// small caps add a few.
type GlyphFonts struct {
	list     []GlyphFont
	overflow bool
}

// Add interns face and size (not upright) in t and returns the glyph
// Font index, or packedFontOverflow when the table is full.
func (t *GlyphFonts) Add(face Face, size float64) uint16 {
	return t.add(face, size, false, maxGlyphFonts)
}

// add interns face, size and orientation with at most limit entries
// (tests use a small limit). A full table returns packedFontOverflow and
// sets t.overflow.
func (t *GlyphFonts) add(face Face, size float64, upright bool, limit int) uint16 {
	for i, f := range t.list {
		if f.Face == face && f.Size == size && f.Upright == upright {
			return uint16(i)
		}
	}
	if len(t.list) >= min(limit, maxGlyphFonts) {
		t.overflow = true
		return packedFontOverflow
	}
	t.list = append(t.list, GlyphFont{Face: face, Size: size, Upright: upright})
	return uint16(len(t.list) - 1)
}

// Overflow reports whether some glyph's font did not fit in t; such
// glyphs are not drawn.
func (t *GlyphFonts) Overflow() bool { return t != nil && t.overflow }

// Len returns the number of faces/sizes/orientations in t.
func (t *GlyphFonts) Len() int {
	if t == nil {
		return 0
	}
	return len(t.list)
}

// Face returns the face of glyph Font index i.
func (t *GlyphFonts) Face(i uint16) Face {
	if t == nil || int(i) >= len(t.list) {
		return nil
	}
	return t.list[i].Face
}

// Size returns the font size of glyph Font index i.
func (t *GlyphFonts) Size(i uint16) float64 {
	if t == nil || int(i) >= len(t.list) {
		return 0
	}
	return t.list[i].Size
}

// FaceOf returns g's face.
func (g PackedGlyph) FaceOf(t *GlyphFonts) Face { return t.Face(g.FontIndex()) }

// SizeOf returns g's font size.
func (g PackedGlyph) SizeOf(t *GlyphFonts) float64 { return t.Size(g.FontIndex()) }

// Pack converts shaped glyphs to the compact layout form using t for
// their faces, sizes and orientations.
func (t *GlyphFonts) Pack(src Glyphs) PackedGlyphs {
	return t.pack(src, maxGlyphFonts)
}

func (t *GlyphFonts) pack(src Glyphs, limit int) PackedGlyphs {
	if len(src) == 0 {
		return nil
	}
	out := make(PackedGlyphs, len(src))
	for i, g := range src {
		out[i] = PackedGlyph{
			X: g.X, Advance: g.Advance, ID: g.ID,
			font:    t.add(g.Face, g.Size, g.Upright, limit),
			Cluster: clampCluster(g.Cluster),
			XOffset: float32(g.XOffset), YOffset: float32(g.YOffset),
		}
	}
	return out
}

// PackGlyphs converts shaped glyphs to the compact layout form.
func PackGlyphs(src Glyphs) (PackedGlyphs, *GlyphFonts) {
	fonts := &GlyphFonts{}
	if len(src) == 0 {
		return nil, fonts
	}
	fonts.list = make([]GlyphFont, 0, 2)
	return fonts.Pack(src), fonts
}

// unpackGlyphs materializes a run for the public Glyphs drawing paths.
func unpackGlyphs(run PackedGlyphs, fonts *GlyphFonts, dst Glyphs) Glyphs {
	dst = dst[:0]
	for _, g := range run {
		dst = append(dst, Glyph{
			Face: g.FaceOf(fonts), ID: g.ID, Upright: g.UprightOf(fonts), Size: g.SizeOf(fonts),
			Cluster: int(g.Cluster), X: g.X, Advance: g.Advance,
			XOffset: float64(g.XOffset), YOffset: float64(g.YOffset),
		})
	}
	return dst
}

// packedScratch pools the temporary Glyph slices used to unpack compact
// runs for drawing. DrawText and friends read the slice only for the
// duration of the call.
var packedScratch = sync.Pool{New: func() any {
	g := make(Glyphs, 0, 256)
	return &g
}}

func withUnpacked(run PackedGlyphs, fonts *GlyphFonts, fn func(Glyphs)) {
	buf := packedScratch.Get().(*Glyphs)
	gs := unpackGlyphs(run, fonts, *buf)
	fn(gs)
	if cap(gs) <= 16<<10 {
		// A Glyph holds a Face: do not keep a page's faces alive in the
		// pool. gs may be a new, larger array; entries past len(gs) were
		// cleared when they were last pooled.
		clear(gs)
		*buf = gs[:0]
		packedScratch.Put(buf)
	}
}

// DrawPackedText is DrawText for compact layout glyph runs.
func DrawPackedText(c *gfx.Canvas, run PackedGlyphs, fonts *GlyphFonts, origin geom.Point, paint gfx.Paint) {
	if len(run) == 0 {
		return
	}
	withUnpacked(run, fonts, func(gs Glyphs) { DrawText(c, gs, origin, paint) })
}

// DrawPackedTextSource is DrawTextSource for compact layout glyph runs.
func DrawPackedTextSource(c *gfx.Canvas, run PackedGlyphs, fonts *GlyphFonts, src string, origin geom.Point, paint gfx.Paint) {
	if len(run) == 0 {
		return
	}
	withUnpacked(run, fonts, func(gs Glyphs) { DrawTextSource(c, gs, src, origin, paint) })
}

// StrokePackedText is StrokeText for compact layout glyph runs.
func StrokePackedText(c *gfx.Canvas, run PackedGlyphs, fonts *GlyphFonts, origin geom.Point, style gfx.StrokeStyle, paint gfx.Paint) {
	if len(run) == 0 {
		return
	}
	withUnpacked(run, fonts, func(gs Glyphs) { StrokeText(c, gs, origin, style, paint) })
}
