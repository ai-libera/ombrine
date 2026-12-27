package textgrid

import (
	"image"
	"testing"
)

func TestDeferredPlaceholder(t *testing.T) {
	r := renderer{opts: Options{Cache: NewImageCache()}}
	src := &image.RGBA{Rect: image.Rect(0, 0, 2, 2), Pix: make([]byte, 8)}
	if _, id := r.scaled(src, 0, 0, 2, 2, 2, 2); id != 0 {
		t.Error("cached placeholder")
	}
	src.Stride, src.Pix = 8, make([]byte, 16)
	src.Pix[3] = 255
	if pix, id := r.scaled(src, 0, 0, 2, 2, 2, 2); id == 0 || pix.Pix[3] != 255 {
		t.Error("cache did not return decoded pixels")
	}
}
