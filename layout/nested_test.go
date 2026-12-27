package layout

import (
	"fmt"
	"image"
	"strings"
	"testing"

	"browser/gfx"
	"browser/html"
	"browser/internal/geom"
	"browser/resource"
	"browser/style"
)

func TestNestedLayoutWork(t *testing.T) {
	for _, tc := range []struct {
		name, style string
		height      float64
	}{
		{"table", "display:table;height:100%", 844},
		{"minimum", "display:flex;min-height:100%", 844},
		{"ratio", "display:flex;aspect-ratio:1", 390},
	} {
		for _, n := range []int{5, 8, 10, 20, 40} {
			t.Run(fmt.Sprintf("%s/%d", tc.name, n), func(t *testing.T) {
				src := nestedPage(tc.style, n)
				doc := html.ParseString(src, html.ParseOptions{})
				// A single pass counts all the work, including intrinsic sizing.
				tr := Layout(doc, style.NewResolver(doc), resource.Null{}, Viewport{W: 390, H: 844, DPR: 1, NoScrollbars: true})
				if tr.err != nil {
					t.Fatal(tr.err)
				}
				if l := tr.lc; l.degraded != 0 || l.work > 24*n {
					t.Fatalf("work %d at depth %d, degraded %d", l.work, n, l.degraded)
				}
				p := page{t, doc, tr}
				p.expect("end", 0, 844, 390, 16)
				for i := 0; i < n; i++ {
					b, s := p.box(fmt.Sprintf("b%d", i)), p.box(fmt.Sprintf("s%d", i))
					if b.W() <= 0 || s.W() <= 0 || !near(b.H(), tc.height) || !near(s.Min.X, b.Min.X) || !near(s.Min.Y, b.Min.Y) {
						t.Fatalf("level %d: box %v, sibling %v", i, b, s)
					}
					if tc.name == "table" {
						if !near(b.Min.Y, 16*float64(i)) || !near(s.H(), 16) {
							t.Fatalf("level %d: table %v, sibling %v", i, b, s)
						}
					} else if !near(b.Min.Y, 0) || !near(s.H(), tc.height) || i > 0 && !near(b.Min.X, p.box(fmt.Sprintf("s%d", i-1)).Max.X) {
						t.Fatalf("level %d: flex %v, sibling %v", i, b, s)
					}
				}
			})
		}
	}
}

func layoutWithBudget(tr *Tree, limit int) {
	clearLayout(tr.Root, 0)
	l := tr.lc
	l.pass = lpassSeq.Add(1)
	l.budget = l.work + limit
	l.layoutRoot(tr.Root)
	l.settlePending(0)
	tr.computeOverflow()
	tr.buildDisplayList()
}

func TestExhaustedLayoutPaintsFollowingContent(t *testing.T) {
	p := layoutHTML(t, `<!doctype html><style>body{margin:0;line-height:20px}</style>
 <div>Before</div><div style="display:flex"><div id=a>One</div><div id=b>Two</div></div>
 <div id=end style="background:red">After</div>`, 320, 200)
	tr := p.tr
	layoutWithBudget(tr, 3)
	if tr.lc.degraded == 0 {
		t.Fatal("did not exhaust work budget")
	}
	a, b := p.box("a"), p.box("b")
	if a.W() <= 0 || b.W() <= 0 || !near(a.Max.X, b.Min.X) {
		t.Fatalf("items %v %v", a, b)
	}
	p.expect("end", 0, 40, 320, 20)
	img := image.NewRGBA(image.Rect(0, 0, 320, 200))
	tr.Paint(gfx.NewCanvas(img), geom.RectXYWH(0, 0, 320, 200))
	if c := img.RGBAAt(300, 50); c.R != 255 || c.G != 0 || c.B != 0 || c.A != 255 {
		t.Errorf("following background = %v", c)
	}
}

func nestedPage(rule string, n int) string {
	var src strings.Builder
	src.WriteString(`<!doctype html><style>html,body,#root{height:100%;margin:0;line-height:16px}.box{` + rule + `}</style><div id=root>`)
	for i := 0; i < n; i++ {
		fmt.Fprintf(&src, `<div class=box id=b%d><div id=s%d>a b</div>`, i, i)
	}
	src.WriteString(strings.Repeat("</div>", n) + `</div><div id=end>end</div>`)
	return src.String()
}

func BenchmarkNestedLayout(b *testing.B) {
	for _, rule := range []string{"display:table;height:100%", "display:flex;min-height:100%", "display:flex;aspect-ratio:1"} {
		for _, depth := range []int{8, 12, 20} {
			b.Run(fmt.Sprintf("%s/%d", rule, depth), func(b *testing.B) {
				doc := html.ParseString(nestedPage(rule, depth), html.ParseOptions{})
				r := style.NewResolver(doc)
				vp := Viewport{W: 390, H: 844, DPR: 1, NoScrollbars: true}
				var tr *Tree
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					tr = Layout(doc, r, resource.Null{}, vp)
				}
				b.ReportMetric(float64(tr.lc.work), "work/op")
			})
		}
	}
}

func tableEdits() func(int) *Tree {
	var src strings.Builder
	src.WriteString(`<!doctype html><table style="border-collapse:separate">`)
	for row := 0; row < 300; row++ {
		src.WriteString("<tr>")
		for col := 0; col < 6; col++ {
			fmt.Fprintf(&src, `<td id=c%d_%d>Item %d</td>`, row, col, row*6+col)
		}
		src.WriteString("</tr>")
	}
	src.WriteString("</table>")
	doc, r := incrDoc(src.String())
	vp := Viewport{W: 1280, H: 800, DPR: 1}
	tr := Layout(doc, r, resource.Null{}, vp)
	cell := doc.GetElementByID("c0_0")
	return func(i int) *Tree {
		cell.SetAttribute("style", fmt.Sprintf("padding-bottom:%dpx", 10+i%2))
		tr = Relayout(tr, doc, r, resource.Null{}, vp)
		return tr
	}
}

func TestIncrementalTableCells(t *testing.T) {
	edit := tableEdits()
	var firstHeight float64
	for i := 0; i < 3; i++ {
		tr := edit(i)
		cell, ok := tr.BorderBox(tr.doc.GetElementByID("c0_0"))
		if i == 0 {
			firstHeight = cell.H()
		}
		if !ok || !near(cell.H(), firstHeight+float64(i%2)) {
			t.Fatalf("edit %d: unexpected cell height %v (initial %v)", i, cell.H(), firstHeight)
		}
		// Rows after the edited row can reuse both the natural measurement
		// and the final sized layout. Only the latter counts in hits.
		if tr.lc.hits < 299*6 {
			t.Fatalf("edit %d: %d layout hits, work %d", i, tr.lc.hits, tr.lc.work)
		}
	}
}

func BenchmarkIncrementalTableCells(b *testing.B) {
	edit := tableEdits()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		edit(i)
	}
}

func TestNestedTableBudgetPositions(t *testing.T) {
	for limit := 1; limit <= 24; limit++ {
		p := layoutHTML(t, `<!doctype html><table><tr><td><table><tr><td id=a>A</td><td id=b>B</td></tr><tr><td id=c>C</td></tr></table></td></tr></table>`, 320, 200)
		layoutWithBudget(p.tr, limit)
		a, b, c := p.box("a"), p.box("b"), p.box("c")
		if b.Min.X <= a.Min.X || c.Min.Y <= a.Min.Y {
			t.Fatalf("budget +%d: cells %v %v %v", limit, a, b, c)
		}
	}
}
