package text

import (
	"testing"
	"unsafe"
)

// PackedGlyphs are the layout's retained shaped runs: keep the compact
// representation from growing back toward text.Glyph.
func TestPackedGlyphSizeAndPack(t *testing.T) {
	if s := unsafe.Sizeof(PackedGlyph{}); s > 32 {
		t.Errorf("PackedGlyph is %d bytes, want <= 32", s)
	}
	src := Glyphs{
		{Face: nil, ID: 7, Size: 16, Cluster: 0, X: 0, Advance: 8.5},
		{Face: nil, ID: 8, Size: 16, Cluster: 1, X: 8.5, Advance: 9, YOffset: -2.25},
		{Face: nil, ID: 9, Size: 20, Cluster: 3, X: 17.5, Advance: 10, XOffset: 1.5, Upright: true},
	}
	gs, fonts := PackGlyphs(src)
	if len(gs) != len(src) || fonts.Len() != 2 {
		t.Fatalf("packed %d glyphs, %d fonts", len(gs), fonts.Len())
	}
	if gs[0].FontIndex() != gs[1].FontIndex() || gs[0].FontIndex() == gs[2].FontIndex() {
		t.Errorf("font indices %d %d %d", gs[0].FontIndex(), gs[1].FontIndex(), gs[2].FontIndex())
	}
	if gs[0].UprightOf(fonts) || gs[1].UprightOf(fonts) || !gs[2].UprightOf(fonts) || gs[2].FontIndex() != 1 {
		t.Errorf("upright flag lost or leaked into the font index: %+v", gs)
	}
	if gs[1].Cluster != 1 || gs[2].Cluster != 3 {
		t.Errorf("clusters %d %d", gs[1].Cluster, gs[2].Cluster)
	}
	if gs[1].YOffset != -2.25 || gs[2].XOffset != 1.5 || gs[2].SizeOf(fonts) != 20 {
		t.Errorf("field lost: %+v %+v", gs[1], gs[2])
	}
	u := unpackGlyphs(gs, fonts, nil)
	if u[0].Upright || u[1].Upright || !u[2].Upright || u[1].YOffset != -2.25 || u[2].Size != 20 {
		t.Errorf("round trip lost a field: %+v", u)
	}
	var other GlyphFonts
	reuse := other.Pack(src[:1])
	if len(reuse) != 1 || reuse[0].ID != 7 || other.Len() != 1 {
		t.Errorf("Pack on a fresh table: %+v, fonts %d", reuse, other.Len())
	}
}

// A small limit exercises the overflow path of the 16-bit table: a font
// that does not fit gets the overflow index, which resolves to no face, so
// the glyph is skipped instead of being drawn with another run font.
func TestPackedGlyphOverflow(t *testing.T) {
	var fonts GlyphFonts
	if i := fonts.add(nil, 1, false, 2); i != 0 {
		t.Fatalf("first font: index %d", i)
	}
	if i := fonts.add(nil, 2, true, 2); i != 1 {
		t.Fatalf("second font: index %d", i)
	}
	if i := fonts.add(nil, 1, false, 2); i != 0 || fonts.Overflow() {
		t.Fatalf("known font: index %d, overflow %v", i, fonts.Overflow())
	}
	if i := fonts.add(nil, 3, false, 2); i != packedFontOverflow || !fonts.Overflow() {
		t.Fatalf("overflow font: index %d, overflow %v", i, fonts.Overflow())
	}

	var packed GlyphFonts
	gs := packed.pack(Glyphs{{Size: 1, Advance: 5}, {Size: 2, Advance: 6}, {Size: 3, Advance: 7}, {Size: 1, Advance: 8}}, 2)
	if len(gs) != 4 || !packed.Overflow() || packed.Len() != 2 {
		t.Fatalf("packed %d glyphs, overflow %v, %d fonts", len(gs), packed.Overflow(), packed.Len())
	}
	if gs[2].FontIndex() != packedFontOverflow || gs[2].Advance != 7 || gs[3].FontIndex() != 0 {
		t.Errorf("overflow glyph %+v, next %+v", gs[2], gs[3])
	}
	g := gs[2]
	if g.FaceOf(&packed) != nil || g.SizeOf(&packed) != 0 || g.UprightOf(&packed) {
		t.Error("overflow index resolves to a real font")
	}
	if maxGlyphFonts != int(packedFontOverflow) {
		t.Errorf("maxGlyphFonts %d reaches the overflow index", maxGlyphFonts)
	}
}

func TestPackedGlyphClusterLimits(t *testing.T) {
	var fonts GlyphFonts
	gs := fonts.Pack(Glyphs{{Size: 1, Upright: true, Cluster: 1 << 40}, {Size: 3, Cluster: -1 << 40}})
	if gs[0].Cluster != 1<<31-1 || gs[1].Cluster != -1<<31 {
		t.Errorf("clusters not clamped: %d %d", gs[0].Cluster, gs[1].Cluster)
	}
	u := unpackGlyphs(gs, &fonts, nil)
	if !u[0].Upright || u[1].Upright || u[1].Size != 3 || u[0].Size != 1 {
		t.Errorf("unpack: %+v", u)
	}
}

// Orientation is part of a table entry: the same face and size upright
// and sideways get two entries, and indexes past bit 15 (the old upright
// flag) resolve unmasked.
func TestPackedGlyphOrientationAndHighIndex(t *testing.T) {
	var fonts GlyphFonts
	gs := fonts.Pack(Glyphs{{Size: 16}, {Size: 16, Upright: true}, {Size: 16}})
	if fonts.Len() != 2 || gs[0].FontIndex() != gs[2].FontIndex() || gs[0].FontIndex() == gs[1].FontIndex() ||
		gs[0].UprightOf(&fonts) || !gs[1].UprightOf(&fonts) {
		t.Errorf("orientation entries: %d fonts, %+v", fonts.Len(), gs)
	}

	big := GlyphFonts{list: make([]GlyphFont, 40000)}
	big.list[33000] = GlyphFont{Size: 33, Upright: true}
	g := PackedGlyph{font: 33000}
	if g.FontIndex() != 33000 || g.SizeOf(&big) != 33 || !g.UprightOf(&big) {
		t.Errorf("high index: %d, size %v, upright %v", g.FontIndex(), g.SizeOf(&big), g.UprightOf(&big))
	}
}
