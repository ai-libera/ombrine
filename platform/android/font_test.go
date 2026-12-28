//go:build linux || ios

package android

import "testing"

func TestMobileFontScale(t *testing.T) {
	w := &Window{}
	f, ok := any(w).(interface{ FontScale() float64 })
	if !ok {
		t.Fatal("shell font preference unavailable")
	}
	if f.FontScale() != 1 {
		t.Error("missing CONFIG should use normal text")
	}
	for _, tc := range []struct {
		dpi, font      int
		density, scale float64
	}{
		{360000, 850, 2.25, 0.85},
		{420000, 1000, 2.625, 1},
		{420000, 1300, 2.625, 1.3},
		{480000, 2000, 3, 2},
		{320000, 3118, 2, 3.118},
		{0, 5000, 1, 1},
	} {
		msg := new(enc).i32(1080).i32(1920).i32(tc.dpi).i32(tc.font).u32(0).i32(1080).i32(1920).
			i32(0).i32(0).i32(0).i32(0).i32(0).i32(1)
		w.cfg, ok = parseConfig(msg.b)
		if !ok || f.FontScale() != tc.scale || w.ScaleFactor() != tc.density {
			t.Errorf("CONFIG %+v: font %v, density %v", tc, f.FontScale(), w.ScaleFactor())
		}
	}
}
