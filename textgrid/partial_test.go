package textgrid_test

import (
	"strings"
	"testing"

	"browser/textgrid"
)

func TestPartialOverlayKeepsVisibleLink(t *testing.T) {
	// A 30-char link whose midpoint and right half are covered by an
	// opaque fixed overlay must still keep its visible left portion as an
	// interactive link with a [1] marker in -dump.
	g := ptRender(t, `<!doctype html><style>
body { margin: 0; }
a { display: inline-block; width: 320px; }
.ov { position: fixed; top: 0; left: 96px; width: 300px; height: 48px; background: #fff; }
</style>
<a href="https://example.com/visible">VisiblePart CoveredMiddleAndRight</a>
<div class="ov">OverlayText</div>`, 60)
	dump := g.Dump(textgrid.DumpOptions{})
	if !strings.Contains(dump, "VisiblePart") {
		t.Fatalf("visible part missing:\n%s", dump)
	}
	var link *textgrid.Elem
	for i := range g.Elems {
		if g.Elems[i].Kind == textgrid.ElemLink {
			link = &g.Elems[i]
			break
		}
	}
	if link == nil {
		t.Fatal("no link elem found")
	}
	if len(link.Rects) == 0 {
		t.Fatalf("partly covered link lost all its rects; dump:\n%s", dump)
	}
	if !strings.Contains(dump, "[1]") {
		t.Fatalf("partly covered link lost its [1] marker:\n%s", dump)
	}
	// None of the link's rects may extend into the covered overlay column (col >= 12).
	for _, r := range link.Rects {
		if r.C1 > 12 {
			t.Errorf("link rect %+v extends into opaque overlay starting at col 12", r)
		}
	}
}

func TestPartialOverlayHole(t *testing.T) {
	g := ptRender(t, `<!doctype html><style>body{margin:0}a{display:inline-block;width:240px}div{position:fixed;left:40px;top:0;width:32px;height:48px;background:white}</style><a href="/x">abcdefghijklmnopqrstuvwxyz</a><div>Hole</div>`, 50)
	if len(g.Elems) != 1 {
		t.Fatal(len(g.Elems))
	}
	rs := g.Elems[0].Rects
	if len(rs) != 2 || rs[0].C1 != 5 || rs[1].C0 != 9 {
		t.Fatalf("expected gap at columns 5..8, got %+v", rs)
	}
}

func TestPartialOverlayIntact(t *testing.T) {
	for _, pos := range []string{"fixed", "sticky", "absolute", "relative"} {
		t.Run(pos, func(t *testing.T) {
			g := ptRender(t, `<!doctype html><style>body{margin:0}div{position:`+pos+`;top:0;z-index:2;background:white;width:240px}a,textarea{display:block;border:1px solid;width:48px;height:16px}textarea{height:48px}</style><div><a href="/x" aria-label="Home"><svg width="16" height="16"><rect width="16" height="16"/></svg></a><textarea rows="3">Go</textarea></div>`, 50)
			txt := ptText(g)
			if len(g.Elems) != 2 || !strings.Contains(txt, "┌──────┐") || !strings.Contains(txt, "│[Home]│") {
				t.Fatalf("lost border or control:\n%s", txt)
			}
			for _, e := range g.Elems {
				if len(e.Rects) != 1 || e.Rects[0].R1-e.Rects[0].R0 < 3 {
					t.Errorf("fragmented %+v", e.Rects)
				}
			}
		})
	}
}

func TestPartialOverlayDeep(t *testing.T) {
	g := ptRender(t, `<!doctype html><style>body{margin:0}div{position:absolute;background:white;width:240px;height:48px}</style>`+strings.Repeat("<div>", 80)+`<a href="/x">Inside</a>`+strings.Repeat("</div>", 80), 50)
	if len(g.Elems) != 1 || len(g.Elems[0].Rects) != 1 {
		t.Fatalf("lost nested link: %s", ptText(g))
	}
}
