package jpeg

import (
	"bytes"
	"errors"
	"image"
	stdjpeg "image/jpeg"
	"math/bits"
	"testing"

	"browser/imagecodec/internal/common"
)

// stripDHTSegments removes all DHT segments from a baseline JPEG stream.
func stripDHTSegments(data []byte) []byte {
	out := append([]byte(nil), data[:2]...)
	i := 2
	for i+2 <= len(data) {
		if data[i] != 0xFF {
			return append(out, data[i:]...)
		}
		for i+1 < len(data) && data[i+1] == 0xFF {
			i++
		}
		m := data[i+1]
		if m == 0xDA || m == 0xD9 {
			return append(out, data[i:]...)
		}
		l := int(data[i+2])<<8 | int(data[i+3])
		if m != 0xC4 {
			out = append(out, data[i:i+2+l]...)
		}
		i += 2 + l
	}
	return out
}

func TestDefaultHuffmanTables(t *testing.T) {
	// Baseline color and grayscale JPEGs with DHT stripped decode identically
	// to the originals using Annex K.3 tables.
	for _, gray := range []bool{false, true} {
		orig := encodeStd(t, synth(64, 48, gray), 85)
		noDHT := stripDHTSegments(orig)
		if len(noDHT) >= len(orig) {
			t.Fatal("failed to strip DHT")
		}
		want, err := Decode(orig, opts())
		if err != nil {
			t.Fatal(err)
		}
		got, err := Decode(noDHT, opts())
		if err != nil {
			t.Fatalf("gray=%v: decode without DHT failed: %v", gray, err)
		}
		if p, md := compare(got, want); md != 0 {
			t.Fatalf("gray=%v: PSNR %.1f maxDiff %d, want exact match", gray, p, md)
		}
	}

	// Missing Huffman table selector >= 2 must still be rejected.
	badSel := []byte{0xFF, 0xD8}
	badSel = append(badSel, reviewQuant()...)
	badSel = append(badSel, reviewSOF(0xC0, 8, 8, 1)...)
	badSel = append(badSel, seg(0xDA, 1, 1, 0x22, 0, 63, 0)...)
	badSel = append(badSel, 0xFF, 0xD9)
	if _, err := Decode(badSel, opts()); !errors.Is(err, common.ErrFormat) {
		t.Fatalf("missing selector 2: got %v, want ErrFormat", err)
	}

	// Progressive JPEG without DHT must still be rejected.
	progNoDHT := []byte{0xFF, 0xD8}
	progNoDHT = append(progNoDHT, reviewQuant()...)
	progNoDHT = append(progNoDHT, reviewSOF(0xC2, 8, 8, 1)...)
	progNoDHT = append(progNoDHT, seg(0xDA, 1, 1, 0x00, 0, 0, 0)...)
	progNoDHT = append(progNoDHT, 0xFF, 0xD9)
	if _, err := Decode(progNoDHT, opts()); !errors.Is(err, common.ErrFormat) {
		t.Fatalf("progressive without DHT: got %v, want ErrFormat", err)
	}
}

func TestDecodeYCbCrZeroAlloc(t *testing.T) {
	if raceSlowdown != 1 {
		t.Skip("skipping allocation count under -race")
	}
	data := stripDHTSegments(encodeStd(t, synth(320, 240, false), 85))
	dst, err := DecodeYCbCrInto(nil, data, opts())
	if err != nil {
		t.Fatal(err)
	}
	allocs := testing.AllocsPerRun(20, func() {
		out, err := DecodeYCbCrInto(dst, data, opts())
		if err != nil || out != dst {
			t.Fatalf("unexpected err=%v same=%v", err, out == dst)
		}
	})
	if allocs != 0 {
		t.Fatalf("steady-state DecodeYCbCrInto allocated %.1f times per frame, want 0", allocs)
	}
}

// buildNonInterleavedJPEG synthesizes a valid baseline sequential color JPEG
// where each of Y, Cb, Cr is coded in its own single-component SOS scan,
// with spatially varying DC and AC[1] coefficients.
func buildNonInterleavedJPEG(w, h, hY, vY int) []byte {
	out := []byte{0xFF, 0xD8}
	// JFIF APP0 so every decoder agrees on YCbCr.
	out = append(out, seg(0xE0, 'J', 'F', 'I', 'F', 0, 1, 1, 0, 0, 1, 0, 1, 0, 0)...)
	// Quantization table 0: all 4s.
	q := make([]byte, 65)
	for i := 1; i < 65; i++ {
		q[i] = 4
	}
	out = append(out, seg(0xDB, q...)...)
	// SOF0 with 3 components: Y=(hY,vY), Cb=(1,1), Cr=(1,1).
	out = append(out, seg(0xC0,
		8, byte(h>>8), byte(h), byte(w>>8), byte(w), 3,
		1, byte(hY<<4|vY), 0,
		2, 0x11, 0,
		3, 0x11, 0,
	)...)
	// DC table 0: 7 3-bit codes 000..110 for sizes 0..6 (avoiding all-ones).
	out = append(out, seg(0xC4,
		0x00,
		0, 0, 7, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
		0, 1, 2, 3, 4, 5, 6,
	)...)
	// AC table 0: code "0" -> 0x00 (EOB), code "10" -> 0x01 (run 0, size 1).
	out = append(out, seg(0xC4,
		0x10,
		1, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
		0x00, 0x01,
	)...)

	putVLI := func(bw *bitWriter, v int) {
		if v == 0 {
			bw.put(0, 3) // size 0
			return
		}
		absV := v
		if absV < 0 {
			absV = -absV
		}
		sz := uint(bits.Len(uint(absV)))
		bw.put(uint32(sz), 3)
		if v > 0 {
			bw.put(uint32(v), sz)
		} else {
			bw.put(uint32(v+(1<<sz)-1), sz)
		}
	}

	type compSpec struct {
		id     byte
		ch, cv int
	}
	specs := []compSpec{{1, hY, vY}, {2, 1, 1}, {3, 1, 1}}
	for ci, sp := range specs {
		cw := (w*sp.ch + hY - 1) / hY
		ch := (h*sp.cv + vY - 1) / vY
		bxN := (cw + 7) / 8
		byN := (ch + 7) / 8
		out = append(out, seg(0xDA, 1, sp.id, 0x00, 0, 63, 0)...)
		bw := &bitWriter{}
		prevDC := 0
		for by := 0; by < byN; by++ {
			for bx := 0; bx < bxN; bx++ {
				target := ((bx*13 + by*19 + ci*23) % 41) - 20
				putVLI(bw, target-prevDC)
				prevDC = target
				// AC[1] = +1 or -1 depending on block position.
				bw.put(0b10, 2) // symbol 0x01
				if (bx+by+ci)&1 == 0 {
					bw.put(1, 1) // +1
				} else {
					bw.put(0, 1) // -1
				}
				bw.put(0, 1) // EOB
			}
		}
		out = append(out, bw.flush()...)
	}
	return append(out, 0xFF, 0xD9)
}

func TestNonInterleavedSequential(t *testing.T) {
	subsamplings := []struct {
		name   string
		hY, vY int
		ratio  image.YCbCrSubsampleRatio
	}{
		{"444", 1, 1, image.YCbCrSubsampleRatio444},
		{"422", 2, 1, image.YCbCrSubsampleRatio422},
		{"420", 2, 2, image.YCbCrSubsampleRatio420},
		{"440", 1, 2, image.YCbCrSubsampleRatio440},
		{"411", 4, 1, image.YCbCrSubsampleRatio411},
		{"410", 4, 2, image.YCbCrSubsampleRatio410},
	}
	sizes := [][2]int{{32, 32}, {17, 15}, {25, 19}}
	for _, sub := range subsamplings {
		for _, sz := range sizes {
			data := buildNonInterleavedJPEG(sz[0], sz[1], sub.hY, sub.vY)
			ref, err := stdjpeg.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("%s %v: stdlib decode failed: %v", sub.name, sz, err)
			}
			o := opts()
			o.NoFancyUpsampling = true
			got, err := Decode(data, o)
			if err != nil {
				t.Fatalf("%s %v: Decode failed: %v", sub.name, sz, err)
			}
			if p, md := compare(got, ref); md > 3 {
				t.Errorf("%s %v: PSNR %.1f dB, max diff %d vs stdlib", sub.name, sz, p, md)
			}
			ycc, err := DecodeYCbCrInto(nil, data, opts())
			if err != nil {
				t.Fatalf("%s %v: DecodeYCbCrInto failed: %v", sub.name, sz, err)
			}
			if ycc.SubsampleRatio != sub.ratio || ycc.Rect != image.Rect(0, 0, sz[0], sz[1]) {
				t.Errorf("%s %v: ycc ratio=%v rect=%v", sub.name, sz, ycc.SubsampleRatio, ycc.Rect)
			}
			refYCC := ref.(*image.YCbCr)
			for y := 0; y < sz[1]; y++ {
				for x := 0; x < sz[0]; x++ {
					dy := int(ycc.Y[ycc.YOffset(x, y)]) - int(refYCC.Y[refYCC.YOffset(x, y)])
					dcb := int(ycc.Cb[ycc.COffset(x, y)]) - int(refYCC.Cb[refYCC.COffset(x, y)])
					dcr := int(ycc.Cr[ycc.COffset(x, y)]) - int(refYCC.Cr[refYCC.COffset(x, y)])
					if dy < -2 || dy > 2 || dcb < -2 || dcb > 2 || dcr < -2 || dcr > 2 {
						t.Fatalf("%s %v (%d,%d): YCbCr diff %d,%d,%d", sub.name, sz, x, y, dy, dcb, dcr)
					}
				}
			}
		}
	}
}

func BenchmarkDecodeYCbCr720p(b *testing.B) {
	data := stripDHTSegments(encodeStd(b, benchImage(b, 1280, 720), 85))
	dst, err := DecodeYCbCrInto(nil, data, opts())
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := DecodeYCbCrInto(dst, data, opts()); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDecodeRGBA720p(b *testing.B) {
	data := stripDHTSegments(encodeStd(b, benchImage(b, 1280, 720), 85))
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Decode(data, opts()); err != nil {
			b.Fatal(err)
		}
	}
}
