package canvas

import (
	"encoding/binary"
	"slices"
	"testing"

	"golang.org/x/image/font/gofont/goregular"

	"browser/gfx/text"
)

// capsFont gives Go Regular one GSUB substitution, A -> i, whose
// narrow advance makes a second reduction visible. For locl only
// the Turkish language system enables the substitution.
func capsFont(t *testing.T, tag string) []byte {
	t.Helper()
	be := binary.BigEndian
	face := newCtx(1, 1).face()
	a, _ := face.GlyphIndex('A')
	i, _ := face.GlyphIndex('i')
	count := uint16(1)
	if tag == "locl" {
		count = 0
	}
	var table []byte
	words := func(v ...uint16) {
		for _, n := range v {
			table = be.AppendUint16(table, n)
		}
	}
	words(1, 0, 10, 44, 58)
	words(1)
	table = append(table, "latn"...)
	words(8, 10, 1)
	table = append(table, "TRK "...)
	words(18)
	words(0, 0xffff, count, 0)
	words(0, 0xffff, 1, 0)
	words(1)
	table = append(table, tag...)
	words(8, 0, 1, 0)
	words(1, 4, 1, 0, 1, 8) // one SingleSubst lookup
	words(2, 8, 1, uint16(i), 1, 1, uint16(a))

	// Insert a directory record and shift the existing table offsets.
	font := slices.Clone(goregular.TTF)
	n := be.Uint16(font[4:])
	pos := 12
	for j := 12; j < 12+16*int(n); j += 16 {
		if string(font[j:j+4]) < "GSUB" {
			pos = j + 16
		}
		be.PutUint32(font[j+8:], be.Uint32(font[j+8:])+16)
	}
	be.PutUint16(font[4:], n+1)
	record := make([]byte, 16)
	copy(record, "GSUB")
	be.PutUint32(record[8:], uint32(len(font)+16))
	be.PutUint32(record[12:], uint32(len(table)))
	return append(slices.Insert(font, pos, record...), table...)
}

func TestCapsSubstitutions(t *testing.T) {
	for _, tc := range []struct{ tag, variant string }{
		{"c2sc", "all-small-caps"}, {"c2pc", "all-petite-caps"}, {"titl", "titling-caps"}, {"locl", "normal"},
	} {
		t.Run(tc.tag, func(t *testing.T) {
			db := fonts().NewDocumentDB()
			if _, err := db.AddWebFont("CapsFixture", capsFont(t, tc.tag), text.WebFontDescriptor{}); err != nil {
				t.Fatal(err)
			}
			c := NewContext2D(1, 1, db, DefaultOptions())
			c.SetFont("40px CapsFixture")
			a := c.layoutText("A").glyphs[0]
			i := c.layoutText("i").glyphs[0]
			if a.ID == i.ID {
				t.Fatal("missing default A")
			}
			c.SetFontVariantCaps(tc.variant)
			if tc.tag == "locl" {
				c.SetLang("tr")
			}
			gs := c.layoutText("Aa").glyphs
			if len(gs) != 2 || gs[0].ID != i.ID || gs[0].Size != 40 {
				t.Fatalf("%s substitution failed: %+v", tc.tag, gs)
			}
			if tc.tag == "c2sc" || tc.tag == "c2pc" {
				if gs[1].ID != a.ID || gs[1].Size != 28 {
					t.Errorf("synthesized a = %+v, want A at 28px (glyph %d)", gs[1], a.ID)
				}
			}
		})
	}
}

func TestCapsCombiningMarks(t *testing.T) {
	c := newCtx(1, 1)
	c.SetFont("40px sans-serif")
	c.SetFontVariantCaps("petite-caps")
	for _, s := range []string{"e\u0301", "e\u0903", "e\u20dd"} {
		got := c.layoutText(s).glyphs
		want := text.Shape(c.face(), 28, "E"+s[1:], text.ShapeOptions{})
		if !slices.Equal(got, want) {
			t.Errorf("%q shaped as %+v, want %+v", s, got, want)
		}
	}
}

func TestCapsGeneration(t *testing.T) {
	db := fonts().NewDocumentDB()
	wf, err := db.AddPendingWebFont("PendingCaps", text.WebFontDescriptor{Block: true}, func() { t.Error("unexpected font load") })
	if err != nil {
		t.Fatal(err)
	}
	c := NewContext2D(1, 1, db, DefaultOptions())
	c.SetFont("40px PendingCaps")
	c.SetFontVariantCaps("all-small-caps")
	before := c.MeasureText("A").Width
	old := c.face()
	if len(c.featCache) == 0 {
		t.Fatal("missing feature probes")
	}
	if err := wf.SetData(capsFont(t, "c2sc")); err != nil {
		t.Fatal(err)
	}
	if after := c.MeasureText("A").Width; after >= before {
		t.Errorf("loaded caps width %g, fallback %g", after, before)
	}
	for k := range c.featCache {
		if k.face == old {
			t.Fatal("feature cache retained fallback after font load")
		}
	}
}

func TestCapsRTLExpansion(t *testing.T) {
	c := newCtx(1, 1)
	gs := shapeCaps(c.face(), 40, "Aßb", text.ShapeOptions{RTL: true}, capsLower)
	if len(gs) != 4 {
		t.Fatalf("expected BSSA, got %+v", gs)
	}
	for j, r := range "BSSA" {
		id, _ := c.face().GlyphIndex(r)
		if gs[j].ID != id || gs[j].Cluster != []int{3, 1, 1, 0}[j] || gs[j].Size != []float64{28, 28, 28, 40}[j] {
			t.Errorf("glyph %d: %+v", j, gs[j])
		}
	}
}
