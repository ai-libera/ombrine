package layout

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"browser/gfx/text"
	"browser/html"
	"browser/resource"
	"browser/style"
)

func verticalPage(t *testing.T, body string) *page {
	t.Helper()
	db := resource.Null{}.Fonts().NewDocumentDB()
	return verticalLayout(t, body, db)
}

// Exact glyph IDs and pixel comparisons require the reference subsets.
func verticalReferencePage(t *testing.T, body string) *page {
	t.Helper()
	dir := os.Getenv("OMBRINE_VERTICAL_FONTS")
	if dir == "" {
		t.Skip("set OMBRINE_VERTICAL_FONTS to the directory containing Sans.otf and Serif.otf")
	}
	db := resource.Null{}.Fonts().NewDocumentDB()
	for _, name := range []string{"Sans", "Serif"} {
		font, err := os.ReadFile(filepath.Join(dir, name+".otf"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.AddWebFont("Test"+name, font, text.WebFontDescriptor{}); err != nil {
			t.Fatal(err)
		}
	}
	return verticalLayout(t, body, db)
}

func verticalLayout(t *testing.T, body string, db *text.FontDB) *page {
	t.Helper()
	doc := html.ParseString(reset+`<style>body{font:20px/1.35 TestSans} .v{writing-mode:vertical-rl;height:180px}</style>`+body, html.ParseOptions{})
	res := style.NewResolver(doc)
	res.Engine.FontRatios = FontRatios(func() *text.FontDB { return db })
	tr := Layout(doc, res, resource.Null{DB: db}, Viewport{W: 200, H: 200, DPR: 1})
	if tr.err != nil {
		t.Fatal(tr.err)
	}
	return &page{t, doc, tr}
}

func verticalGlyphs(p *page, id string) text.Glyphs {
	var gs text.Glyphs
	for _, fr := range textFrags(p, id) {
		for _, g := range unpackGlyphsForTest(fr.glyphs, fr.gfonts) {
			g.X += fr.x
			gs = append(gs, g)
		}
	}
	return gs
}

func TestVerticalTextOrientation(t *testing.T) {
	p := verticalPage(t, `<div class=v id=m>A直A</div>
 <div class=v id=u style="text-orientation:upright">A直A</div>
 <div class=v id=s style="text-orientation:sideways">A直A</div>
 <div id=h style="text-orientation:upright">A直A</div>`)
	m, u, s, h := verticalGlyphs(p, "m"), verticalGlyphs(p, "u"), verticalGlyphs(p, "s"), verticalGlyphs(p, "h")
	if len(m) != 3 || len(u) != 3 || len(s) != 3 || len(h) != 3 {
		t.Fatal("expected three glyphs per line")
	}
	for i := range m {
		if !near(u[i].X, float64(20*i)) || !near(u[i].Advance, 20) || u[i].XOffset < 10 {
			t.Errorf("upright %d: %+v", i, u[i])
		}
		if s[i].X != h[i].X || s[i].XOffset != h[i].XOffset || s[i].Advance != h[i].Advance {
			t.Errorf("sideways differs from horizontal at %d", i)
		}
	}
	if m[0].Advance >= 20 || m[0].XOffset != 0 || !near(m[1].X, m[0].Advance) || !near(m[2].X, m[1].X+20) || m[1].XOffset < 10 || m[2].XOffset != 0 {
		t.Errorf("mixed: %+v", m)
	}
}

func TestVerticalPunctuation(t *testing.T) {
	const str = "「直骨海。」、（）ー…"
	p := verticalReferencePage(t, `<div class=v id=v lang=ja style="height:220px">`+str+`</div><div id=h lang=ja>`+str+`</div>`)
	v, h := verticalGlyphs(p, "v"), verticalGlyphs(p, "h")
	if len(v) != len([]rune(str)) || len(v) != len(h) {
		t.Fatalf("glyph counts %d %d", len(v), len(h))
	}
	for i, r := range []rune(str) {
		if r == '…' {
			if v[i].Upright || v[i].ID != h[i].ID {
				t.Errorf("mixed ellipsis should stay sideways: %+v", v[i])
			}
			continue
		}
		punct := i == 0 || i >= 4
		if (v[i].ID != h[i].ID) != punct || !near(v[i].X, 20*float64(i)) || !near(v[i].XOffset, 17.6) {
			t.Errorf("%c: horizontal %d, vertical %+v", r, h[i].ID, v[i])
		}
	}
}

func TestVerticalTextGeometry(t *testing.T) {
	for _, wm := range []string{"vertical-rl", "vertical-lr"} {
		p := verticalPage(t, `<div id=v style="writing-mode:`+wm+`;height:40px">直骨海直</div>`)
		n := p.doc.GetElementByID("v").FirstChild
		var firstX float64
		for i := 0; i < 4; i++ {
			rs := p.tr.RangeRects(n, i, n, i+1)
			if len(rs) != 1 || !near(rs[0].H(), 20) {
				t.Fatalf("%s character %d range %v", wm, i, rs)
			}
			r := rs[0]
			if i == 0 {
				firstX = r.Min.X
			}
			if i == 2 && (r.Min.X == firstX || (r.Min.X > firstX) != (wm == "vertical-lr")) {
				t.Errorf("%s second column %v", wm, r)
			}
			if i%2 == 1 {
				if c := p.tr.CaretRect(n, i); !near(c.Min.Y, r.Min.Y) {
					t.Errorf("caret %v, range %v", c, r)
				}
			}
			if node, off, ok := p.tr.TextPositionAt(r.Min.X+r.W()/2, r.Min.Y+4); !ok || node != n || off != i {
				t.Errorf("%s hit %d got offset %d ok %v", wm, i, off, ok)
			}
		}
	}
}

// Section 6 of the CJK sample, with fixed web fonts for both columns.
func TestVerticalSectionSix(t *testing.T) {
	p := verticalReferencePage(t, `<style>.vwrap{display:flex;gap:16px;align-items:flex-start}
 .vert{writing-mode:vertical-rl;height:110px;font-size:18px;border:1px solid #ccc;padding:4px}
 .serif{font-family:TestSerif}</style>
 <div class="vwrap">
 <div class="vert" lang="ja">「直骨海。」</div>
 <div class="vert serif" lang="ja">「直骨海。」</div>
 </div>`)
	const w, h = 200, 124
	got := paintTree(p.tr, w, h)
	file, err := os.ReadFile("testdata/vertical/section6.png.base64")
	if err != nil {
		t.Fatal(err)
	}
	want, err := png.Decode(base64.NewDecoder(base64.StdEncoding, bytes.NewReader(file)))
	if err != nil {
		t.Fatal(err)
	}
	if want.Bounds() != image.Rect(0, 0, w, h) {
		t.Fatal(want.Bounds())
	}
	bad := 0
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, g, b, a := want.At(x, y).RGBA()
			for k, v := range [4]uint32{r, g, b, a} {
				d := int(got[4*(y*w+x)+k]) - int(v>>8)
				// Allow subpixel coverage differences across rasterizers.
				if d > 48 || d < -48 {
					bad++
					break
				}
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d pixels differ from section 6", bad)
	}
}

func TestVerticalTextCh(t *testing.T) {
	p := verticalPage(t, `<style>div{font:20px/1 Go;width:5ch;writing-mode:vertical-rl}</style>
 <div id=s>00000</div><div id=u style="text-orientation:upright">00000</div>`)
	if u, s := p.box("u"), p.box("s"); !near(u.W(), 100) || !near(u.H(), 100) || s.W() >= 95 || !near(s.W(), s.H()) {
		t.Errorf("upright %v, mixed %v", u, s)
	}
}

func TestVerticalMongolian(t *testing.T) {
	p := verticalPage(t, `<div class=v id=u style="text-orientation:upright">ᠮᠣᠨ ᠭᠣᠯ</div>`)
	gs := verticalGlyphs(p, "u")
	if len(gs) == 0 {
		t.Fatal("empty run")
	}
	for _, g := range gs {
		if g.XOffset > 10 {
			t.Fatal("intrinsically vertical Mongolian was counter-rotated")
		}
	}
}

func checkSidewaysInk(t *testing.T, p *page, id string) {
	t.Helper()
	gs := verticalGlyphs(p, id)
	if len(gs) != 3 {
		t.Fatalf("#%s: expected three glyphs, got %d", id, len(gs))
	}
	for _, g := range gs {
		if g.Upright {
			t.Errorf("#%s: unexpected counter-rotation %+v", id, g)
			break
		}
	}
}

func TestVerticalEscapingOverlays(t *testing.T) {
	p := verticalPage(t, `<div class=v>
 <div id=f style="position:fixed;writing-mode:horizontal-tb">「直」</div>
 <div style="position:fixed;writing-mode:horizontal-tb"><p id=n>「直」</p></div>
 <div id=a style="position:absolute;writing-mode:horizontal-tb">「直」</div>
 <div style="position:relative"><div id=c style="position:absolute">「直」</div></div></div>`)
	for _, id := range []string{"f", "n", "a"} {
		checkSidewaysInk(t, p, id)
	}
	if gs := verticalGlyphs(p, "c"); len(gs) != 3 || !gs[1].Upright {
		t.Errorf("contained absolute text: %+v", gs)
	}
}

func TestVerticalSidewaysOverride(t *testing.T) {
	for _, wm := range []string{"sideways-lr", "sideways-rl"} {
		p := verticalPage(t, `<div id=v style="writing-mode:`+wm+`;height:180px"><span style="writing-mode:horizontal-tb">「直」</span></div>`)
		checkSidewaysInk(t, p, "v")
	}
}

func TestVerticalUprightDirection(t *testing.T) {
	for _, wm := range []string{"vertical-lr", "vertical-rl"} {
		p := verticalPage(t, `<div dir=rtl id=v style="writing-mode:`+wm+`;height:180px;text-orientation:upright">אב</div>
 <div dir=rtl id=s style="writing-mode:`+wm+`;height:180px"><span style="text-orientation:upright">אב</span></div>
 <div dir=rtl id=h style="text-orientation:upright">אב</div>`)
		for _, id := range []string{"v", "s", "h"} {
			gs := verticalGlyphs(p, id)
			if len(gs) != 2 || (gs[0].Cluster == 0) != (id != "h") || id == "v" && !near(gs[0].X, 0) {
				t.Errorf("%s #%s order or alignment: %+v", wm, id, gs)
			}
		}
	}
}
