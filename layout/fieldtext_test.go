package layout

import (
	"image/color"
	"testing"
)

// The scrollbar of an overflowing textarea takes its room from the
// content box, not from the page around it, and is painted.
func TestTextareaScrollbarInside(t *testing.T) {
	const long = "1\n2\n3\n4\n5\n6\n7\n8"
	for _, style := range []string{
		"",
		"display:block",
		"position:relative",
		"width:200px;height:60px",
		"box-sizing:content-box;width:200px;height:60px;padding:5px",
		"box-sizing:content-box;min-width:300px;max-height:50px",
	} {
		box := func(value string) (*Tree, *Box) {
			doc, _, tr, _ := sbPage(t, `<!doctype html><style>body{margin:0}textarea{margin:0;border:0;background:#fff}</style>`+
				`<textarea id=a rows=4 cols=30 style="`+style+`">`+value+`</textarea>`)
			b := tr.boxOf[doc.GetElementByID("a")]
			if b == nil {
				t.Fatalf("%q: no box", style)
			}
			return tr, b
		}
		_, short := box("1")
		tr, b := box(long)
		if short.sbW() != 0 || b.sbW() != classicScrollbarSize {
			t.Errorf("%q: gutters %v and %v, want 0 and %v", style, short.sbW(), b.sbW(), classicScrollbarSize)
		}
		if b.W != short.W || b.H != short.H {
			t.Errorf("%q: %vx%v with overflow, %vx%v without", style, b.W, b.H, short.W, short.H)
		}
		// the track, beside the thumb
		track := sbLight.track
		want := color.RGBA{R: track.R, G: track.G, B: track.B, A: track.A}
		img := sbPaint(tr, 800, 600) // (sets b.ax, b.ay)
		x, y := int(b.ax+b.W)-2, int(b.ay+b.H/2)
		if got := img.RGBAAt(x, y); got != want {
			t.Errorf("%q: no scrollbar at %d,%d: %v, want %v", style, x, y, got, want)
		}
	}
}
