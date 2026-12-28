package layout

import "browser/gfx/text"

// unpackGlyphsForTest rebuilds the public Glyph form for tests that
// inspect faces and sizes.
func unpackGlyphsForTest(gs text.PackedGlyphs, fonts *text.GlyphFonts) text.Glyphs {
	out := make(text.Glyphs, len(gs))
	for i, g := range gs {
		out[i] = text.Glyph{
			Face: g.FaceOf(fonts), ID: g.ID, Upright: g.UprightOf(fonts), Size: g.SizeOf(fonts),
			Cluster: int(g.Cluster), X: g.X, Advance: g.Advance,
			XOffset: float64(g.XOffset), YOffset: float64(g.YOffset),
		}
	}
	return out
}
