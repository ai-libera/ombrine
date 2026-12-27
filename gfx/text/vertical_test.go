package text

import (
	"encoding/binary"
	"image"
	"testing"

	"browser/gfx"
	"browser/internal/geom"
)

func TestVerticalOrientation(t *testing.T) {
	for class, rs := range map[voClass]string{
		voU:  "直骨海한あカ𠀀😀Ａ",
		voTu: "。、ぁ",
		voTr: "「」（）ー",
		voR:  "A12(…א",
	} {
		for _, r := range rs {
			if got := verticalOrientation(r); got != class {
				t.Errorf("%U: got %d, want %d", r, got, class)
			}
		}
	}
	for i, r := range verticalRanges {
		if r.lo > r.hi || i > 0 && verticalRanges[i-1].hi >= r.lo {
			t.Fatalf("invalid range %d: %+v", i, r)
		}
	}
}

func TestVerticalMetrics(t *testing.T) {
	var h [36]byte
	binary.BigEndian.PutUint16(h[34:], 2)
	v := []byte{3, 232, 0, 9, 4, 176, 0, 0, 0, 1}
	o := []byte{0, 1, 0, 0, 3, 112, 0, 1, 0, 1, 3, 132}
	m := readVerticalMetrics(h[:], v, o, 1000)
	if m.advance(0) != 1 || m.advance(1) != 1.2 || m.advance(65535) != 1.2 || m.origin(0, 0) != .88 || m.origin(1, 0) != .9 {
		t.Fatal("wrong long metric or vertical origin")
	}
	for i := 0; i < 8; i++ {
		m = readVerticalMetrics(h[:], v[:i], o[:i], 1000)
		if m.advance(1) != 1 || m.origin(1, .75) != .75 {
			t.Fatal("truncated tables should use em defaults")
		}
	}
}

func TestVerticalFallback(t *testing.T) {
	face := NewCellFontDB().Match(nil, 400, StyleNormal, 100)
	gs := Shape(face, 20, "A「。海", ShapeOptions{Orientation: VerticalMixed, LetterSpacing: 2})
	if len(gs) != 4 || gs[0].Upright || gs[1].Upright || !gs[2].Upright || !gs[3].Upright || gs[2].Advance != 22 || gs[3].X != gs[2].X+22 {
		t.Fatalf("mixed fallback: %+v", gs)
	}
}

func TestVerticalUprightRTL(t *testing.T) {
	face := NewCellFontDB().Match(nil, 400, StyleNormal, 100)
	gs := Shape(face, 20, "אב", ShapeOptions{Orientation: VerticalUpright, RTL: true})
	if len(gs) != 2 || gs[0].Cluster != 0 {
		t.Errorf("expected logical order: %+v", gs)
	}
}

type recordGlyphSink struct {
	accept bool
	glyphs int
	fills  int
}

func (s *recordGlyphSink) Fill(*gfx.Path, gfx.FillRule, gfx.Paint, *gfx.VectorState) { s.fills++ }
func (s *recordGlyphSink) Stroke(*gfx.Path, gfx.StrokeStyle, gfx.Paint, *gfx.VectorState) {
}
func (s *recordGlyphSink) Image(image.Image, geom.Rect, geom.Rect, gfx.Filter, *gfx.VectorState) {}
func (s *recordGlyphSink) Mask(*image.Alpha, int, int, gfx.Paint, *gfx.VectorState)              {}
func (s *recordGlyphSink) PushLayer(gfx.LayerOptions, *gfx.VectorState)                          {}
func (s *recordGlyphSink) PopLayer()                                                             {}
func (s *recordGlyphSink) DrawGlyphs(run ShapedRun, _ string, _ geom.Point, _ gfx.Paint, _ *gfx.StrokeStyle, _ *gfx.VectorState) bool {
	s.glyphs += len(run)
	return s.accept
}

func TestVectorGlyphSinkUpright(t *testing.T) {
	cell := NewCellFontDB().Match(nil, 400, StyleNormal, 100)
	run := Shape(cell, 16, "縦書き", ShapeOptions{Orientation: VerticalMixed})
	if len(run) != 3 || !run[0].Upright {
		t.Fatalf("expected upright cell glyphs, got %+v", run)
	}
	c := gfx.NewCanvas(image.NewRGBA(image.Rect(0, 0, 64, 64)))
	accept := &recordGlyphSink{accept: true}
	c.SetVectorSink(accept)
	DrawTextSource(c, run, "縦書き", geom.Pt(0, 12), gfx.SolidRGBA(0, 0, 0, 255))
	if accept.glyphs != 3 || accept.fills != 0 {
		t.Fatalf("accepting sink: glyphs=%d fills=%d, want 3 and 0", accept.glyphs, accept.fills)
	}
	decline := &recordGlyphSink{accept: false}
	c.SetVectorSink(decline)
	DrawTextSource(c, run, "縦書き", geom.Pt(0, 12), gfx.SolidRGBA(0, 0, 0, 255))
	if decline.glyphs != 3 || decline.fills != 1 {
		t.Fatalf("declining sink: glyphs=%d fills=%d, want 3 and 1", decline.glyphs, decline.fills)
	}
}
