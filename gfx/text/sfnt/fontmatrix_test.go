package sfnt

import (
	"math"
	"testing"
)

// matrixFont builds a single-glyph font. Each INDEX contains one short
// object. Fixed-width DICT offsets keep the Top DICT length predictable.
func matrixFont(upem int, cff2 bool, top, fd []byte) []byte {
	index := func(data []byte) []byte {
		n := be16s(1)
		if cff2 {
			n = be32s(1)
		}
		return cat(n, []byte{1, 1, byte(1 + len(data))}, data)
	}
	// Move to (10,20), then draw to (110,220).
	cs := []byte{149, 159, 21, 239, 28, 0, 200, 5}
	if !cff2 {
		cs = append(cs, 14)
	}
	chars := index(cs)
	tabs := hBase(1)
	tabs["head"] = headTable(upem, false)
	if cff2 {
		size := len(top) + 6 + 7
		hdr := cat([]byte{2, 0, 5}, be16s(size))
		off := len(hdr) + size + 4
		dict := cat(top, int5(off), []byte{17}, int5(off+len(chars)), []byte{12, 36})
		tabs["CFF2"] = cat(hdr, dict, be32s(0), chars, index(nil))
	} else {
		hdr := cat([]byte{1, 0, 4, 1}, index([]byte("A")))
		size := len(top) + 6
		if fd != nil {
			size += 5 + 7 + 7
		} // ROS, FDArray and FDSelect
		off := len(hdr) + 5 + size + 4
		dict := cat(top, int5(off), []byte{17})
		var tail []byte
		if fd != nil {
			fda := index(fd)
			start := off + len(chars)
			dict = cat([]byte{139, 139, 139, 12, 30}, dict, int5(start), []byte{12, 36}, int5(start+len(fda)), []byte{12, 37})
			tail = cat(fda, []byte{0, 0})
		}
		tabs["CFF "] = cat(hdr, index(dict), be32s(0), chars, tail)
	}
	return buildFont(0x4F54544F, tabs)
}

func TestCFFFontMatrix(t *testing.T) {
	// DICT reals use packed decimal nibbles.
	matrix := func(a, c, d, x, y []byte) []byte { return cat(a, []byte{139}, c, d, x, y, []byte{12, 7}) }
	zero := []byte{139}
	scale := func(s []byte) []byte { return matrix(s, zero, s, zero, zero) }
	one := []byte{30, 0x0a, 0x00, 0x1f} // .001
	two := []byte{30, 0x0a, 0x00, 0x2f} // .002
	shear := matrix(two, []byte{30, 0x0a, 0, 0x05, 0xff}, two, []byte{30, 0x0a, 0x01, 0xff}, []byte{30, 0xe0, 0xa0, 0x2f})
	for _, tc := range []struct {
		name       string
		upem       int
		cff2       bool
		top, fd    []byte
		start, end Point
	}{
		{"shear and translation", 1000, false, shear, nil, Point{40, 20}, Point{340, 420}},
		{"default", 2048, false, nil, nil, Point{20.48, 40.96}, Point{225.28, 450.56}},
		{"CID without top", 1000, false, nil, scale(two), Point{20, 40}, Point{220, 440}},
		{"CID with top", 1000, false, scale(one), []byte{141, 139, 139, 142, 144, 129, 12, 7}, Point{25, 50}, Point{225, 650}},
		{"CFF2 top", 2000, true, scale(two), nil, Point{40, 80}, Point{440, 880}},
		{"matching UPM", 2048, false, scale([]byte{30, 0x0a, 0, 0x04, 0x88, 0x28, 0x12, 0x5f}), nil, Point{10, 20}, Point{110, 220}},
		{"extreme matrix", 1000, false, scale([]byte{30, 0x1b, 0x20, 0x0f}), nil, Point{10, 20}, Point{110, 220}},
		{"short matrix", 1000, false, []byte{140, 12, 7}, nil, Point{10, 20}, Point{110, 220}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, err := Parse(matrixFont(tc.upem, tc.cff2, tc.top, tc.fd))
			if err != nil {
				t.Fatal(err)
			}
			var b Buffer
			check := func(s []Segment, err error, start, end Point) {
				t.Helper()
				if err != nil || len(s) < 2 {
					t.Fatalf("outline: %v, %d segments", err, len(s))
				}
				for i, want := range []Point{start, end} {
					p := s[i].Args[0]
					if !(math.Hypot(p.X-want.X, p.Y-want.Y) < 1e-6) {
						t.Errorf("point %d = %v, want %v", i, p, want)
					}
				}
			}
			s, err := f.LoadGlyph(&b, 0)
			check(s, err, tc.start, tc.end)
			s, err = f.LoadGlyphRaw(&b, 0)
			check(s, err, Point{10, 20}, Point{110, 220})
		})
	}
}
