package imagecodec

import (
	"bytes"
	"image"
	"image/color"
	stdjpeg "image/jpeg"
	"math"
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
