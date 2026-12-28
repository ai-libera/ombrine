package layout

import (
	"image"
	"testing"

	"browser/gfx"
	"browser/gfx/text"
	"browser/html"
	"browser/internal/geom"
	"browser/resource"
	"browser/style"
)

// A scrolled textarea with a tiny line-height paints: the first visible
// line index overflowed int and sliced the lines out of range.
func TestTextareaTinyLineHeightScrollPaints(t *testing.T) {
	src := `<!doctype html><style>body{margin:0}textarea{overflow:scroll;box-sizing:border-box;height:10px;padding:0 0 100px 0;border:0;line-height:1e-25px}</style><body><textarea id="ta">a</textarea></body>`
	doc := html.ParseString(src, html.ParseOptions{})
	tr := Layout(doc, style.NewResolver(doc), resource.Null{DB: text.NewFontDB()}, Viewport{W: 400, H: 200, DPR: 1})
	ta := doc.GetElementByID("ta")
	tr.SetScroll(ta, 0, 100)
	if _, sy := tr.ScrollPosition(ta); sy <= 0 {
		t.Fatalf("scrollTop %v, want the textarea scrolled", sy)
	}
	tr.Paint(gfx.NewCanvas(image.NewRGBA(image.Rect(0, 0, 400, 200))), geom.RectXYWH(0, 0, 400, 200))
	if tr.err != nil {
		t.Fatalf("paint failed: %v", tr.err)
	}
}
