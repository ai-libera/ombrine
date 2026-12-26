package imagecodec

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	stdjpeg "image/jpeg"
	stdpng "image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// stripDHT removes all DHT (0xFFC4) marker segments before SOS from a JPEG.
func stripDHT(data []byte) []byte {
	if len(data) < 2 || data[0] != 0xFF || data[1] != 0xD8 {
		return data
	}
	out := append([]byte(nil), data[:2]...)
	i := 2
	for i+2 <= len(data) {
		if data[i] != 0xFF {
			return append(out, data[i:]...)
		}
		for i+1 < len(data) && data[i+1] == 0xFF {
			i++
		}
		if i+1 >= len(data) {
			return append(out, data[i:]...)
		}
		m := data[i+1]
		if m == 0xDA || m == 0xD9 {
			return append(out, data[i:]...)
		}
		if m == 0x01 || (m >= 0xD0 && m <= 0xD7) {
			out = append(out, 0xFF, m)
			i += 2
			continue
		}
		if i+4 > len(data) {
			return append(out, data[i:]...)
		}
		l := int(data[i+2])<<8 | int(data[i+3])
		if l < 2 || i+2+l > len(data) {
			return append(out, data[i:]...)
		}
		if m != 0xC4 {
			out = append(out, data[i:i+2+l]...)
		}
		i += 2 + l
	}
	return out
}

func makePatternYCbCr(w, h int, ratio image.YCbCrSubsampleRatio) *image.YCbCr {
	m := image.NewYCbCr(image.Rect(0, 0, w, h), ratio)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			m.Y[m.YOffset(x, y)] = uint8(128 + 90*math.Sin(float64(x)/7+float64(y)/11))
			ci := m.COffset(x, y)
			m.Cb[ci] = uint8(128 + 60*math.Cos(float64(x)/13))
			m.Cr[ci] = uint8(128 + 60*math.Sin(float64(y)/9))
		}
	}
	return m
}

func TestMJPEGDefaultDHT(t *testing.T) {
	// Stdlib image/jpeg emits standard Annex K.3 Huffman tables; stripping
	// DHT produces a webcam-style MJPEG frame.
	for _, gray := range []bool{false, true} {
		var src image.Image
		if gray {
			g := image.NewGray(image.Rect(0, 0, 64, 48))
			for y := 0; y < 48; y++ {
				for x := 0; x < 64; x++ {
					g.SetGray(x, y, color.Gray{Y: uint8((x*7 + y*11) & 255)})
				}
			}
			src = g
		} else {
			src = makePatternYCbCr(64, 48, image.YCbCrSubsampleRatio420)
		}
		var buf bytes.Buffer
		if err := stdjpeg.Encode(&buf, src, &stdjpeg.Options{Quality: 85}); err != nil {
			t.Fatal(err)
		}
		orig := buf.Bytes()
		mjpeg := stripDHT(orig)
		if len(mjpeg) >= len(orig) {
			t.Fatal("stripDHT did not remove DHT")
		}
		want, _, err := DecodeBytes(orig, Options{})
		if err != nil {
			t.Fatal(err)
		}
		got, format, err := DecodeBytes(mjpeg, Options{})
		if err != nil {
			t.Fatalf("gray=%v: DecodeBytes on DHT-less MJPEG failed: %v", gray, err)
		}
		if format != FormatJPEG || got.Bounds() != want.Bounds() {
			t.Fatalf("gray=%v: format=%q bounds=%v", gray, format, got.Bounds())
		}
		b := want.Bounds()
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				if got.At(x, y) != want.At(x, y) {
					t.Fatalf("gray=%v: pixel (%d,%d) differs: got %v want %v", gray, x, y, got.At(x, y), want.At(x, y))
				}
			}
		}
	}
}

func TestDecodeYCbCr(t *testing.T) {
	ratios := []image.YCbCrSubsampleRatio{
		image.YCbCrSubsampleRatio444,
		image.YCbCrSubsampleRatio422,
		image.YCbCrSubsampleRatio420,
		image.YCbCrSubsampleRatio440,
		image.YCbCrSubsampleRatio411,
	}
	sizes := [][2]int{{16, 16}, {17, 15}, {64, 48}, {65, 33}}
	for _, r := range ratios {
		for _, sz := range sizes {
			var buf bytes.Buffer
			if err := stdjpeg.Encode(&buf, makePatternYCbCr(sz[0], sz[1], r), &stdjpeg.Options{Quality: 85}); err != nil {
				t.Fatal(err)
			}
			// Test both with DHT and without DHT (MJPEG).
			for _, stripped := range []bool{false, true} {
				data := buf.Bytes()
				if stripped {
					data = stripDHT(data)
				}
				ycc, err := DecodeYCbCr(data, Options{})
				if err != nil {
					t.Fatalf("ratio=%v size=%v stripped=%v: %v", r, sz, stripped, err)
				}
				if ycc.Rect != image.Rect(0, 0, sz[0], sz[1]) {
					t.Fatalf("rect %v, want (0,0)-%v", ycc.Rect, sz)
				}
				// stdlib image/jpeg encodes any YCbCr input as 4:2:0 or 4:4:4/4:2:2/4:4:0/4:1:1
				// depending on its encoder; verify against stdlib Decode of the with-DHT bytes.
				refImg, err := stdjpeg.Decode(bytes.NewReader(buf.Bytes()))
				if err != nil {
					t.Fatal(err)
				}
				refYCC, ok := refImg.(*image.YCbCr)
				if !ok {
					t.Fatalf("stdlib decoded %T", refImg)
				}
				if ycc.SubsampleRatio != refYCC.SubsampleRatio {
					t.Fatalf("ratio=%v: got %v want %v", r, ycc.SubsampleRatio, refYCC.SubsampleRatio)
				}
				for y := 0; y < sz[1]; y++ {
					for x := 0; x < sz[0]; x++ {
						dy := int(ycc.Y[ycc.YOffset(x, y)]) - int(refYCC.Y[refYCC.YOffset(x, y)])
						dcb := int(ycc.Cb[ycc.COffset(x, y)]) - int(refYCC.Cb[refYCC.COffset(x, y)])
						dcr := int(ycc.Cr[ycc.COffset(x, y)]) - int(refYCC.Cr[refYCC.COffset(x, y)])
						if dy < -2 || dy > 2 || dcb < -2 || dcb > 2 || dcr < -2 || dcr > 2 {
							t.Fatalf("ratio=%v size=%v (%d,%d): diff Y=%d Cb=%d Cr=%d", r, sz, x, y, dy, dcb, dcr)
						}
					}
				}
			}
		}
	}

	// Test vector files (including 4:2:2, 4:4:4, 4:4:0, progressive).
	for _, tc := range []struct {
		file  string
		ratio image.YCbCrSubsampleRatio
	}{
		{"base_420.jpg", image.YCbCrSubsampleRatio420},
		{"base_422.jpg", image.YCbCrSubsampleRatio422},
		{"base_444.jpg", image.YCbCrSubsampleRatio444},
		{"prog_420.jpg", image.YCbCrSubsampleRatio420},
	} {
		data, err := os.ReadFile(filepath.Join("testdata/jpeg", tc.file))
		if err != nil {
			continue
		}
		ycc, err := DecodeYCbCr(data, Options{})
		if err != nil {
			t.Errorf("%s: DecodeYCbCr: %v", tc.file, err)
			continue
		}
		if ycc.SubsampleRatio != tc.ratio {
			t.Errorf("%s: ratio %v want %v", tc.file, ycc.SubsampleRatio, tc.ratio)
		}
		// Reuse into the same dst (covers progressive reuse too).
		reused, err := DecodeYCbCrInto(ycc, data, Options{})
		if err != nil || reused != ycc {
			t.Errorf("%s: DecodeYCbCrInto reuse: reused=%v err=%v", tc.file, reused == ycc, err)
		}
	}
}

func TestDecodeYCbCrIntoReuseAndErrors(t *testing.T) {
	var buf1, buf2 bytes.Buffer
	if err := stdjpeg.Encode(&buf1, makePatternYCbCr(64, 48, image.YCbCrSubsampleRatio420), &stdjpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	if err := stdjpeg.Encode(&buf2, makePatternYCbCr(64, 48, image.YCbCrSubsampleRatio420), &stdjpeg.Options{Quality: 60}); err != nil {
		t.Fatal(err)
	}
	f1 := stripDHT(buf1.Bytes())
	f2 := stripDHT(buf2.Bytes())

	dst, err := DecodeYCbCrInto(nil, f1, Options{})
	if err != nil {
		t.Fatal(err)
	}
	yPtr := &dst.Y[0]
	got, err := DecodeYCbCrInto(dst, f2, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got != dst || &got.Y[0] != yPtr {
		t.Fatal("DecodeYCbCrInto did not reuse dst planes")
	}

	// Undersized dst must not be mutated; a fresh *image.YCbCr is returned.
	small := image.NewYCbCr(image.Rect(0, 0, 8, 8), image.YCbCrSubsampleRatio420)
	small.Y[0] = 42
	fresh, err := DecodeYCbCrInto(small, f1, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if fresh == small || small.Y[0] != 42 || small.Rect != image.Rect(0, 0, 8, 8) {
		t.Fatal("undersized dst was mutated or improperly reused")
	}

	// Truncated frame decoded into reused dst must not leak previous frame pixels.
	for i := range dst.Y {
		dst.Y[i] = 250
	}
	sos := bytes.Index(f1, []byte{0xFF, 0xDA})
	trunc := f1[:sos+20]
	part, err := DecodeYCbCrInto(dst, trunc, Options{})
	if part != dst || !errors.Is(err, ErrTruncated) {
		t.Fatalf("truncated reuse: same=%v err=%v", part == dst, err)
	}
	if gotLast := part.Y[part.YOffset(63, 47)]; gotLast != 128 {
		t.Fatalf("undecoded corner = %d, want 128 (stale pixel leaked)", gotLast)
	}

	// Non-YCbCr JPEG (grayscale) -> ErrUnsupported.
	var grayBuf bytes.Buffer
	if err := stdjpeg.Encode(&grayBuf, image.NewGray(image.Rect(0, 0, 16, 16)), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeYCbCr(grayBuf.Bytes(), Options{}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("grayscale JPEG: got %v, want ErrUnsupported", err)
	}

	// Non-JPEG (PNG) -> ErrUnsupported.
	var pngBuf bytes.Buffer
	if err := stdpng.Encode(&pngBuf, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeYCbCr(pngBuf.Bytes(), Options{}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("PNG: got %v, want ErrUnsupported", err)
	}

	// Empty / garbage / limit errors.
	if _, err := DecodeYCbCr(nil, Options{}); !errors.Is(err, ErrTruncated) {
		t.Fatalf("empty: got %v, want ErrTruncated", err)
	}
	if _, err := DecodeYCbCr([]byte("not an image at all"), Options{}); !errors.Is(err, ErrFormat) {
		t.Fatalf("garbage: got %v, want ErrFormat", err)
	}
	if _, err := DecodeYCbCr(f1, Options{Limits: Limits{MaxPixels: 100}}); !errors.Is(err, ErrLimit) {
		t.Fatalf("pixel limit: got %v, want ErrLimit", err)
	}
}
