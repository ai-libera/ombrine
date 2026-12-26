package gfx

import (
	"bytes"
	"image"
	"image/color"
	"testing"

	"browser/internal/geom"
)

func TestFillMaskPatch(t *testing.T) {
	mask := image.NewAlpha(image.Rect(3, -4, 10, 5))
	for i := range mask.Pix {
		mask.Pix[i] = byte(i * 37)
	}
	seam := image.Pt(5, 1)
	dst := image.Rect(-12, 10, 85, 195)
	ref := image.NewAlpha(dst)
	for y := dst.Min.Y; y < dst.Max.Y; y++ {
		for x := dst.Min.X; x < dst.Max.X; x++ {
			sx := min(mask.Rect.Min.X+x-dst.Min.X, seam.X) + max(0, x-dst.Max.X+mask.Rect.Max.X-seam.X)
			sy := min(mask.Rect.Min.Y+y-dst.Min.Y, seam.Y) + max(0, y-dst.Max.Y+mask.Rect.Max.Y-seam.Y)
			ref.SetAlpha(x, y, mask.AlphaAt(sx, sy))
		}
	}
	for _, clip := range []image.Rectangle{dst.Inset(-5), dst.Inset(17), image.Rect(82, 13, 85, 189), image.Rect(-12, 10, -11, 195)} {
		draw := func(patch bool) []byte {
			img := image.NewRGBA(dst.Inset(-5))
			c := NewCanvas(img)
			if patch {
				c.BeginParallel(4)
			}
			c.ClipRect(geom.RectXYWH(float64(clip.Min.X), float64(clip.Min.Y), float64(clip.Dx()), float64(clip.Dy())))
			c.SetGlobalAlpha(.7)
			paint := color.NRGBA{100, 200, 30, 192}
			if patch {
				if !c.FillMaskPatch(mask, seam, dst, paint) {
					t.Fatal("patch rejected")
				}
				c.Flush()
			} else {
				c.FillMask(ref, 0, 0, paint)
			}
			return img.Pix
		}
		if !bytes.Equal(draw(false), draw(true)) {
			t.Errorf("different pixels with clip %v", clip)
		}
	}
}
