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
	if gs[0].Upright() || gs[1].Upright() || !gs[2].Upright() || gs[2].FontIndex() != 1 {
		t.Errorf("upright flag lost or leaked into the font index: %+v", gs)
	}
	if gs[1].Cluster != 1 || gs[2].Cluster != 3 {
		t.Errorf("clusters %d %d", gs[1].Cluster, gs[2].Cluster)
	}
	if gs[1].YOffset != -2.25 || gs[2].XOffset != 1.5 || gs[2].SizeOf(fonts) != 20 {
		t.Errorf("field lost: %+v %+v", gs[1], gs[2])
	}
	var other GlyphFonts
	reuse := other.Pack(src[:1])
	if len(reuse) != 1 || reuse[0].ID != 7 || other.Len() != 1 {
		t.Errorf("Pack on a fresh table: %+v, fonts %d", reuse, other.Len())
	}
}

// The font table saturates at the 15-bit index so the upright flag is
// never overwritten, and out-of-range clusters saturate rather than wrap.
func TestPackedGlyphLimits(t *testing.T) {
	var fonts GlyphFonts
	var last uint16
	for i := 0; i < maxGlyphFonts+10; i++ {
		last = fonts.Add(nil, float64(i))
	}
	if fonts.Len() != maxGlyphFonts || last != maxGlyphFonts-1 {
		t.Errorf("table len %d, last index %d", fonts.Len(), last)
	}
	gs := fonts.Pack(Glyphs{{Size: 1e9, Upright: true, Cluster: 1 << 40}, {Size: 3, Cluster: -1 << 40}})
	if !gs[0].Upright() || gs[0].FontIndex() != maxGlyphFonts-1 || gs[1].Upright() || gs[1].FontIndex() != 3 {
		t.Errorf("index/flag: %+v", gs)
	}
	if gs[0].Cluster != 1<<31-1 || gs[1].Cluster != -1<<31 {
		t.Errorf("clusters not clamped: %d %d", gs[0].Cluster, gs[1].Cluster)
	}
	u := unpackGlyphs(gs, &fonts, nil)
	if !u[0].Upright || u[1].Upright || u[1].Size != 3 {
		t.Errorf("unpack: %+v", u)
	}
}
