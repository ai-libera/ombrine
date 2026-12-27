package layout

import (
	"image"
	"testing"

	"browser/gfx"
	"browser/internal/geom"
)

func TestRotatedTextShadowClipIndependent(t *testing.T) {
	checkShadowClips(t, "")
}

func TestRotatedEmphasisShadowClipIndependent(t *testing.T) {
	checkShadowClips(t, "text-emphasis:circle red;")
}

func checkShadowClips(t *testing.T, emphasis string) {
	t.Helper()
	p := layoutHTML(t, reset+`
		<div style="`+emphasis+`position:absolute;left:40px;top:40px;font:bold 40px/50px 'DejaVu Sans',sans-serif;transform:rotate(17deg);text-shadow:6px 4px 4px #0000ff">Hello</div>
	`, 300, 300)

	paintClip := func(clip geom.Rect) *image.RGBA {
		img := image.NewRGBA(image.Rect(0, 0, 300, 300))
		c := gfx.NewCanvas(img)
		c.FillRect(geom.RectXYWH(0, 0, 300, 300), gfx.SolidRGBA(255, 255, 255, 255))
		c.Save()
		c.ClipRect(clip)
		p.tr.Paint(c, clip)
		c.Restore()
		return img
	}

	full := paintClip(geom.RectXYWH(0, 0, 300, 300))
	band := paintClip(geom.RectXYWH(0, 30, 300, 80))

	// Sanity check: the band actually contains painted shadow pixels.
	redPx, bluePx := 0, 0
	diffPx := 0
	for y := 30; y < 110; y++ {
		for x := 0; x < 300; x++ {
			a := full.RGBAAt(x, y)
			b := band.RGBAAt(x, y)
			if int(a.R) > int(a.B)+10 {
				redPx++
			}
			if int(a.B) > int(a.R)+10 {
				bluePx++
			}
			if a != b {
				diffPx++
			}
		}
	}
	if emphasis != "" && redPx == 0 {
		t.Fatal("no emphasis marks in band")
	}
	if bluePx == 0 {
		t.Fatal("test setup error: no blue shadow pixels in band")
	}
	if diffPx != 0 {
		t.Errorf("rotated blurred text-shadow differs in %d pixels between full clip and band clip", diffPx)
	}
}

func TestFarLeftShadowSourceHidden(t *testing.T) {
	p := layoutHTML(t, reset+`<div style="position:absolute;left:-524200px;top:40px;font:bold 40px/50px sans-serif;text-shadow:524250px 0 4px rgba(0,0,255,.2)">Hello</div>`, 300, 150)
	img := image.NewRGBA(image.Rect(0, 0, 300, 150))
	c := gfx.NewCanvas(img)
	r := geom.RectXYWH(0, 0, 300, 150)
	c.FillRect(r, gfx.SolidRGBA(255, 255, 255, 255))
	p.tr.Paint(c, r)
	seen := false
	for y := 0; y < 150; y++ {
		for x := 0; x < 300; x++ {
			c := img.RGBAAt(x, y)
			if c.R < 200 {
				t.Fatalf("opaque shadow source at (%d,%d): %v", x, y, c)
			}
			if c.B > c.R {
				seen = true
			}
		}
	}
	if !seen {
		t.Fatal("missing translucent shadow")
	}
}
