package hw

import "testing"

func TestDecoderArea(t *testing.T) {
	c := Capability{MaxWidth: 1920, MaxHeight: 1920, MaxPixels: 1920 * 1088}
	for _, size := range []struct {
		w, h int
		want bool
	}{
		{1920, 1080, true}, {1080, 1920, true}, {1088, 1920, true},
		{1920, 1089, false}, {1445, 1445, true}, {1600, 1600, false}, {1921, 720, false},
	} {
		if c.FitsSize(size.w, size.h) != size.want {
			t.Errorf("%dx%d: want fits=%t", size.w, size.h, size.want)
		}
	}
}
