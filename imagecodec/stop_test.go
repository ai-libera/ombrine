package imagecodec

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	stdjpeg "image/jpeg"
	stdpng "image/png"
	"os"
	"testing"
)

func makeStopBMP(w, h int) []byte {
	rb := (w*3 + 3) &^ 3
	pixSize := rb * h
	buf := make([]byte, 14+40+pixSize)
	buf[0], buf[1] = 'B', 'M'
	binary.LittleEndian.PutUint32(buf[2:], uint32(len(buf)))
	binary.LittleEndian.PutUint32(buf[10:], 54)
	binary.LittleEndian.PutUint32(buf[14:], 40)
	binary.LittleEndian.PutUint32(buf[18:], uint32(w))
	binary.LittleEndian.PutUint32(buf[22:], uint32(h))
	binary.LittleEndian.PutUint16(buf[26:], 1)
	binary.LittleEndian.PutUint16(buf[28:], 24)
	return buf
}

func makeStopIndexedBMP(w, h int) []byte {
	rb := (w + 3) &^ 3
	pixSize := rb * h
	hdr := 14 + 40 + 4*256
	buf := make([]byte, hdr+pixSize)
	buf[0], buf[1] = 'B', 'M'
	binary.LittleEndian.PutUint32(buf[2:], uint32(len(buf)))
	binary.LittleEndian.PutUint32(buf[10:], uint32(hdr))
	binary.LittleEndian.PutUint32(buf[14:], 40)
	binary.LittleEndian.PutUint32(buf[18:], uint32(w))
	binary.LittleEndian.PutUint32(buf[22:], uint32(h))
	binary.LittleEndian.PutUint16(buf[26:], 1)
	binary.LittleEndian.PutUint16(buf[28:], 8)
	return buf
}

func makeStopRLE8BMP(w, h int) []byte {
	var rle []byte
	for y := 0; y < h; y++ {
		rem := w
		for rem > 0 {
			n := min(rem, 255)
			rle = append(rle, byte(n), byte(y))
			rem -= n
		}
		rle = append(rle, 0, 0) // EOL
	}
	rle = append(rle, 0, 1) // EOB
	hdr := make([]byte, 14+40+4*256)
	hdr[0], hdr[1] = 'B', 'M'
	binary.LittleEndian.PutUint32(hdr[2:], uint32(len(hdr)+len(rle)))
	binary.LittleEndian.PutUint32(hdr[10:], uint32(len(hdr)))
	binary.LittleEndian.PutUint32(hdr[14:], 40)
	binary.LittleEndian.PutUint32(hdr[18:], uint32(w))
	binary.LittleEndian.PutUint32(hdr[22:], uint32(h))
	binary.LittleEndian.PutUint16(hdr[26:], 1)
	binary.LittleEndian.PutUint16(hdr[28:], 8)
	binary.LittleEndian.PutUint32(hdr[30:], 1) // BI_RLE8
	return append(hdr, rle...)
}

func TestStopCancellation(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 256, 256))
	for i := range src.Pix {
		src.Pix[i] = byte(i*13 + i/257)
	}
	wide := image.NewRGBA(image.Rect(0, 0, 2048, 8))
	for i := range wide.Pix {
		wide.Pix[i] = byte(i * 11)
	}
	var jpgBuf, wideJpgBuf, pngBuf bytes.Buffer
	if err := stdjpeg.Encode(&jpgBuf, src, &stdjpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	if err := stdjpeg.Encode(&wideJpgBuf, wide, &stdjpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	if err := stdpng.Encode(&pngBuf, src); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		data []byte
	}{
		{"jpeg_baseline", jpgBuf.Bytes()},
		{"jpeg_wide_1row", wideJpgBuf.Bytes()},
		{"png", pngBuf.Bytes()},
		{"bmp_24", makeStopBMP(256, 256)},
		{"bmp_indexed", makeStopIndexedBMP(256, 256)},
		{"bmp_rle8", makeStopRLE8BMP(256, 256)},
	}
	if prog, err := os.ReadFile("testdata/jpeg/prog_420.jpg"); err == nil {
		cases = append(cases, struct {
			name string
			data []byte
		}{"jpeg_progressive", prog})
	}

	for _, tc := range cases {
		t.Run(tc.name+"/immediate", func(t *testing.T) {
			m, _, err := DecodeBytes(tc.data, Options{Stop: func() bool { return true }})
			if !errors.Is(err, ErrLimit) || m != nil {
				t.Fatalf("%s: got img=%v err=%v, want nil, ErrLimit", tc.name, m != nil, err)
			}
		})
		t.Run(tc.name+"/mid_decode", func(t *testing.T) {
			polls := 0
			m, _, err := DecodeBytes(tc.data, Options{Stop: func() bool {
				polls++
				return polls >= 2
			}})
			if !errors.Is(err, ErrLimit) || m != nil {
				t.Fatalf("%s: mid-decode stop got img=%v err=%v (polls=%d), want nil, ErrLimit", tc.name, m != nil, err, polls)
			}
		})
		t.Run(tc.name+"/false", func(t *testing.T) {
			m, _, err := DecodeBytes(tc.data, Options{Stop: func() bool { return false }})
			if err != nil || m == nil {
				t.Fatalf("%s: Stop=false failed: img=%v err=%v", tc.name, m != nil, err)
			}
		})
	}

	// DecodeYCbCr also honors Options.Stop.
	t.Run("jpeg_ycbcr/immediate", func(t *testing.T) {
		m, err := DecodeYCbCr(jpgBuf.Bytes(), Options{Stop: func() bool { return true }})
		if !errors.Is(err, ErrLimit) || m != nil {
			t.Fatalf("DecodeYCbCr stop: got img=%v err=%v, want nil, ErrLimit", m != nil, err)
		}
	})
	t.Run("jpeg_ycbcr/mid_decode", func(t *testing.T) {
		polls := 0
		m, err := DecodeYCbCr(jpgBuf.Bytes(), Options{Stop: func() bool {
			polls++
			return polls >= 3
		}})
		if !errors.Is(err, ErrLimit) || m != nil {
			t.Fatalf("DecodeYCbCr mid-decode stop: got img=%v err=%v (polls=%d), want nil, ErrLimit", m != nil, err, polls)
		}
	})
}
