package jpeg

import (
	"errors"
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
