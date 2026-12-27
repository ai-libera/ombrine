package gfx

import (
	"bytes"
	"image"
	"image/color"
	"testing"

	"browser/internal/geom"
)

// Approximate cached text runs with gaps and partially covered stems.
func chatMask(w int) *image.Alpha {
	m := image.NewAlpha(image.Rect(0, 0, w, 14))
	for i := range m.Pix {
		x, y := i%w, i/w
		if x%47 < 40 && y >= (x/7)%5 {
			m.Pix[i] = [...]byte{80, 255, 0, 0, 180, 255, 0}[x%7]
		}
	}
	return m
}

func BenchmarkChatMasks(b *testing.B) {
	c := NewCanvas(image.NewRGBA(image.Rect(0, 0, 960, 1440)))
	name, stamp, body, badge := chatMask(96), chatMask(48), chatMask(520), chatMask(12)
	var ink Paint = color.NRGBA{224, 229, 245, 255}
	var muted Paint = color.NRGBA{141, 160, 180, 180}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for y := 0; y < 1440; y += 48 {
			c.FillMask(name, 60, y, ink)
			c.FillMask(stamp, 168, y, muted)
			c.FillMask(body, 60, y+16, ink)
			for j := 0; j < 5; j++ {
				c.FillMask(badge, 60+j*28, y+32, muted)
			}
		}
	}
}

func TestSolidMaskAllocs(t *testing.T) {
	c := NewCanvas(image.NewRGBA(image.Rect(0, 0, 100, 20)))
	m := chatMask(96)
	var ink Paint = color.NRGBA{100, 80, 40, 200}
	if n := testing.AllocsPerRun(100, func() { c.FillMask(m, 1, 2, ink) }); n != 0 {
		t.Fatalf("solid mask allocated %g times per draw", n)
	}
}

func TestSolidMaskPixels(t *testing.T) {
	m := chatMask(51).SubImage(image.Rect(3, 1, 48, 13)).(*image.Alpha)
	for _, a := range []float64{0, 0.41, 1} {
		for _, ink := range []Paint{nil, color.NRGBA{211, 121, 67, 157}} {
			draw := func(reference bool) []byte {
				dst := image.NewRGBA(image.Rect(-5, 2, 42, 18))
				c := NewCanvas(dst)
				c.FillRect(geom.RectXYWH(-5, 2, 47, 16), color.NRGBA{32, 99, 150, 203})
				c.ClipRect(geom.RectXYWH(-2, 5, 38, 9))
				c.SetGlobalAlpha(a)
				if reference {
					c.paint(c.maskCoverage(m, -7, 3), ink)
				} else {
					c.FillMask(m, -7, 3, ink)
				}
				return dst.Pix
			}
			if !bytes.Equal(draw(false), draw(true)) {
				t.Fatalf("mask differs for alpha %g, paint %v", a, ink)
			}
		}
	}
}

func TestSolidMaskInterrupt(t *testing.T) {
	m := chatMask(32)
	dst := image.NewRGBA(m.Rect)
	c := NewCanvas(dst)
	c.SetInterrupt(func() bool { return true })
	c.work = interruptWork - 2*m.Rect.Dx()
	c.FillMask(m, 0, 0, nil)
	if !c.stopping || dst.Pix[3] == 0 || !bytes.Equal(dst.Pix[dst.Stride:], make([]byte, len(dst.Pix)-dst.Stride)) {
		t.Fatal("expected interruption before the second mask row")
	}
}
