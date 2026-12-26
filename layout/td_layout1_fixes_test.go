package layout

import (
	"image"
	"image/color"
	"testing"

	"browser/dom"
	"browser/gfx"
	"browser/gfx/text"
	"browser/html"
	"browser/internal/geom"
	"browser/resource"
	"browser/style"
)

func absDiff8(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

func assertRGBNear(t *testing.T, label string, got, want [3]uint8, tol int) {
	t.Helper()
	if absDiff8(got[0], want[0]) > tol || absDiff8(got[1], want[1]) > tol || absDiff8(got[2], want[2]) > tol {
		t.Errorf("%s: got rgb(%d,%d,%d), want rgb(%d,%d,%d) (±%d)", label, got[0], got[1], got[2], want[0], want[1], want[2], tol)
	}
}

func paintDoc(t *testing.T, src string, w, h int) *image.RGBA {
	t.Helper()
	p := layoutHTML(t, src, float64(w), float64(h))
	return boxPaintPage(p, w, h)
}

// imgAwareProvider mimics engine/images.go provider.Image: when given an
// <img> node it returns the element's own src image instead of looking up u.
type imgAwareProvider struct {
	fonts    *text.FontDB
	fg       image.Image
	byURL    map[string]image.Image
	divCalls int
}

func (p *imgAwareProvider) Image(n *dom.Node, u string) (image.Image, bool) {
	if n != nil && n.IsHTMLElement("img") {
		return p.fg, true
	}
	if n != nil && n.IsHTMLElement("div") {
		p.divCalls++
	}
	im, ok := p.byURL[u]
	return im, ok
}
func (p *imgAwareProvider) SVGImage(string) (*dom.Document, bool) { return nil, false }
func (p *imgAwareProvider) Canvas(*dom.Node) *image.RGBA          { return nil }
func (p *imgAwareProvider) Fonts() *text.FontDB                   { return p.fonts }

func solidRGBAImg(w, h int, c color.RGBA) *image.RGBA {
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			im.SetRGBA(x, y, c)
		}
	}
	return im
}

// CSS background-image url() on an <img> element must not pass the <img>
// node to res.Image, or the engine returns the element's own src image.
func TestResolveImageCSSBackgroundOnImgElement(t *testing.T) {
	res := &imgAwareProvider{
		fonts: resource.Null{}.Fonts(),
		fg:    solidRGBAImg(20, 20, color.RGBA{255, 0, 0, 255}),
		byURL: map[string]image.Image{
			"bg.png":    solidRGBAImg(40, 40, color.RGBA{0, 200, 0, 255}),
			"divbg.png": solidRGBAImg(40, 40, color.RGBA{0, 0, 200, 255}),
		},
	}
	doc := html.ParseString(reset+`
		<img src="fg.png" style="display:block;width:20px;height:20px;padding:10px;background:url(bg.png)">
		<div style="width:40px;height:40px;background:url(divbg.png)"></div>
	`, html.ParseOptions{})
	r := style.NewResolver(doc)
	tr := Layout(doc, r, res, Viewport{W: 100, H: 100, DPR: 1})
	img := image.NewRGBA(image.Rect(0, 0, 100, 100))
	c := gfx.NewCanvas(img)
	c.FillRect(geom.RectXYWH(0, 0, 100, 100), gfx.SolidRGBA(255, 255, 255, 255))
	tr.Paint(c, geom.RectXYWH(0, 0, 100, 100))

	// Padding ring of <img> (2,2) must show bg.png (green), not fg.png (red).
	assertRGBNear(t, "img background padding pixel", rgbAt(img, 2, 2), [3]uint8{0, 200, 0}, 1)
	// Content area of <img> (20,20) must still show fg.png (red).
	assertRGBNear(t, "img foreground content pixel", rgbAt(img, 20, 20), [3]uint8{255, 0, 0}, 1)
	// Non-img div must show divbg.png (blue) and still pass its node to res.Image.
	assertRGBNear(t, "div background pixel", rgbAt(img, 20, 60), [3]uint8{0, 0, 200}, 1)
	if res.divCalls == 0 {
		t.Errorf("div CSS background did not pass element node to res.Image (needed for animated bg tracking)")
	}
}

// CSS Compositing 1 §5: background-blend-mode blends background layers only
// with the element's own lower background layers and background-color, never
// with the backdrop behind the element.
func TestBackgroundBlendModeIsolated(t *testing.T) {
	img := paintDoc(t, reset+`
		<div style="position:absolute;left:0;top:0;width:60px;height:60px;background:#ff0000">
			<div style="width:60px;height:60px;background-image:linear-gradient(#00ff00,#00ff00);background-blend-mode:multiply"></div>
		</div>
		<div style="position:absolute;left:70px;top:0;width:60px;height:60px;background:#ffffff">
			<div style="width:60px;height:60px;background-color:#ff0000;background-image:linear-gradient(#00ff00,#00ff00);background-blend-mode:multiply"></div>
		</div>
		<div style="position:absolute;left:140px;top:0;width:60px;height:60px;background:#ff0000">
			<div style="width:60px;height:60px;background-image:linear-gradient(rgba(0,255,0,0.5),rgba(0,255,0,0.5));background-blend-mode:multiply"></div>
		</div>
	`, 210, 70)

	// Box 1: green layer with multiply over red parent (no own bg-color) ->
	// isolated from red parent, so paints pure green (0,255,0), not black.
	assertRGBNear(t, "isolated multiply over red parent", rgbAt(img, 30, 30), [3]uint8{0, 255, 0}, 1)
	// Box 2: green layer with multiply over own red bg-color -> black (0,0,0).
	assertRGBNear(t, "multiply with own background-color", rgbAt(img, 100, 30), [3]uint8{0, 0, 0}, 1)
	// Box 3: 50% green layer with multiply over red parent -> isolated 50% green
	// composited SourceOver onto red = (128, 128, 0), not (128, 0, 0).
	assertRGBNear(t, "isolated translucent multiply over red parent", rgbAt(img, 170, 30), [3]uint8{128, 128, 0}, 2)
}

// -webkit-line-clamp must place an ellipsis when non-line block content
// (BFC, flex container, sized empty block) follows the clamp line and is cut.
func TestLineClampTrailingNonLineBlock(t *testing.T) {
	p := layoutHTML(t, reset+`
		<style>.c{display:-webkit-box;-webkit-box-orient:vertical;-webkit-line-clamp:2;overflow:hidden;width:200px;font:16px/20px sans-serif}</style>
		<div id=bfc class=c><div>Line 1<br>Line 2</div><div style="overflow:hidden">BFC after</div></div>
		<div id=sized class=c><div>Line 1<br>Line 2</div><div style="height:20px"></div></div>
		<div id=flex class=c><div>Line 1<br>Line 2</div><div style="display:flex"><span>Flex</span></div></div>
		<div id=empty class=c><div>Line 1<br>Line 2</div><div></div></div>
		<div id=margin class=c><p style="margin:0 0 12px 0">Line 1<br>Line 2</p></div>
	`, 400, 400)

	hasEllipsisIn := func(id string) bool {
		b := p.tr.BoxOf(p.doc.GetElementByID(id))
		found := false
		walkBoxes(b, func(x *Box) bool {
			for _, ln := range x.lines {
				if lineHasEllipsis(ln) {
					found = true
					return false
				}
			}
			return true
		})
		return found
	}

	if !hasEllipsisIn("bfc") {
		t.Errorf("clamped box with trailing overflow:hidden BFC block: missing ellipsis")
	}
	if !hasEllipsisIn("sized") {
		t.Errorf("clamped box with trailing height:20px block: missing ellipsis")
	}
	if !hasEllipsisIn("flex") {
		t.Errorf("clamped box with trailing display:flex block: missing ellipsis")
	}
	if hasEllipsisIn("empty") {
		t.Errorf("clamped box with trailing zero-height empty block: unexpected ellipsis")
	}
	if hasEllipsisIn("margin") {
		t.Errorf("clamped box with bottom margin and no trailing sibling: unexpected ellipsis")
	}
}
