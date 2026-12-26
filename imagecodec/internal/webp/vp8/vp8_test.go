package vp8

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"browser/imagecodec/internal/common"
	"browser/internal/fuzzcheck"
)

// vp8Chunks extracts every "VP8 " payload from a WebP file, including those
// nested in ANMF chunks.
func vp8Chunks(b []byte) [][]byte {
	var out [][]byte
	var walk func(b []byte)
	walk = func(b []byte) {
		for len(b) >= 8 {
			id := string(b[:4])
			sz := int(binary.LittleEndian.Uint32(b[4:8]))
			if sz > len(b)-8 {
				return
			}
			p := b[8 : 8+sz]
			switch id {
			case "VP8 ":
				out = append(out, p)
			case "ANMF":
				if len(p) > 16 {
					walk(p[16:])
				}
			}
			b = b[8+sz+sz&1:]
		}
	}
	if len(b) > 12 {
		walk(b[12:])
	}
	return out
}

func corpus(t testing.TB) [][]byte {
	files, _ := filepath.Glob("../../../testdata/webp/*.webp")
	var out [][]byte
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		out = append(out, vp8Chunks(b)...)
	}
	if len(out) == 0 {
		t.Skip("no corpus")
	}
	return out
}

// TestCoverage checks that the test corpus exercises the decoder's
// features: both loop filters, sharpness, segmentation, multiple token
// partitions and every intra prediction mode.
func TestCoverage(t *testing.T) {
	var st stats
	filterTypes := map[int]int{}
	parts := map[int]int{}
	seg, sharp, lfDelta, skipProb := 0, 0, 0, 0
	l := common.DefaultLimits()
	for _, c := range corpus(t) {
		f, d, err := decode(c, l, &st)
		if err != nil || f == nil {
			t.Fatalf("decode: %v", err)
		}
		filterTypes[d.filterType]++
		parts[d.partMask+1]++
		if d.useSegment && d.updateMap {
			seg++
		}
		if d.sharpness > 0 {
			sharp++
		}
		if d.useLfDelta {
			lfDelta++
		}
		if d.useSkip {
			skipProb++
		}
	}
	t.Logf("filter types %v, partitions %v, segmented %d, sharpness %d, lfdelta %d, skip %d", filterTypes, parts, seg, sharp, lfDelta, skipProb)
	t.Logf("ymodes %v bmodes %v uvmodes %v i4 %d skips %d", st.ymodes[:4], st.bmodes, st.uvmodes[:4], st.i4, st.skips)
	for ft := 0; ft <= 2; ft++ {
		if filterTypes[ft] == 0 {
			t.Errorf("filter type %d not covered", ft)
		}
	}
	if len(parts) < 2 {
		t.Errorf("multiple partitions not covered: %v", parts)
	}
	if seg == 0 || sharp == 0 {
		t.Errorf("segmentation/sharpness not covered")
	}
	for m := 0; m < 4; m++ {
		if st.ymodes[m] == 0 || st.uvmodes[m] == 0 {
			t.Errorf("16x16/chroma mode %d not covered", m)
		}
	}
	for m := 0; m < numBModes; m++ {
		if st.bmodes[m] == 0 {
			t.Errorf("4x4 mode %d not covered", m)
		}
	}
}

func TestTruncatedPartitions(t *testing.T) {
	l := common.DefaultLimits()
	for _, c := range corpus(t) {
		for n := 0; n < len(c); n += len(c)/23 + 1 {
			f, err := Decode(c[:n], l)
			if err == nil && n < len(c) {
				// Allowed only if the encoder padded the stream.
				continue
			}
			if f != nil && f.Rows <= 0 {
				t.Errorf("partial frame without rows")
			}
		}
	}
}

func TestBoolDecoderEOF(t *testing.T) {
	var b boolDec
	b.init([]byte{0xff})
	for i := 0; i < 1000; i++ {
		b.getBit(uint8(i))
	}
	if !b.eof {
		t.Error("eof not flagged")
	}
	b.init(nil)
	b.getValue(16)
	if !b.eof {
		t.Error("eof not flagged on empty input")
	}
}

// boolEnc is the RFC 6386 section 7.3 boolean encoder (inverse of boolDec),
// used to synthesize VP8 test bitstreams for features libwebp never emits.
type boolEnc struct {
	out    []byte
	bottom uint32
	rng    uint32
	cnt    int
}

func newBoolEnc() *boolEnc { return &boolEnc{rng: 255, cnt: 24} }

func (e *boolEnc) addOne() {
	for i := len(e.out) - 1; i >= 0; i-- {
		e.out[i]++
		if e.out[i] != 0 {
			return
		}
	}
}

func (e *boolEnc) putBit(bit int, prob uint8) {
	split := 1 + (((e.rng - 1) * uint32(prob)) >> 8)
	if bit != 0 {
		e.bottom += split
		e.rng -= split
	} else {
		e.rng = split
	}
	for e.rng < 128 {
		e.rng <<= 1
		if e.bottom&(1<<31) != 0 {
			e.addOne()
		}
		e.bottom <<= 1
		e.cnt--
		if e.cnt == 0 {
			e.out = append(e.out, byte(e.bottom>>24))
			e.bottom &= (1 << 24) - 1
			e.cnt = 8
		}
	}
}

func (e *boolEnc) putValue(v, n int) {
	for i := n - 1; i >= 0; i-- {
		e.putBit((v>>uint(i))&1, 0x80)
	}
}

func (e *boolEnc) putSignedValue(v, n int) {
	if v < 0 {
		e.putValue(-v, n)
		e.putBit(1, 0x80)
	} else {
		e.putValue(v, n)
		e.putBit(0, 0x80)
	}
}

func (e *boolEnc) finish() []byte {
	for i := 0; i < 32; i++ {
		e.putBit(0, 0x80)
	}
	return e.out
}

// encodeBlockDC writes a single 4x4 block's tokens with only coefficient 0
// set to val (in -18..18), followed by EOB.
func encodeBlockDC(e *boolEnc, t, ctx, first, val int) {
	prob := &defaultCoeffProb[t]
	if val == 0 {
		e.putBit(0, prob[kBands[first]][ctx][0])
		return
	}
	p := &prob[kBands[first]][ctx]
	e.putBit(1, p[0]) // more tokens
	e.putBit(1, p[1]) // non-zero
	absV := val
	if absV < 0 {
		absV = -absV
	}
	nextCtx := 2
	switch {
	case absV == 1:
		e.putBit(0, p[2])
		nextCtx = 1
	case absV == 2:
		e.putBit(1, p[2])
		e.putBit(0, p[3])
		e.putBit(0, p[4])
	case absV <= 4:
		e.putBit(1, p[2])
		e.putBit(0, p[3])
		e.putBit(1, p[4])
		e.putBit(absV-3, p[5])
	case absV <= 6:
		e.putBit(1, p[2])
		e.putBit(1, p[3])
		e.putBit(0, p[6])
		e.putBit(0, p[7])
		e.putBit(absV-5, 159)
	case absV <= 10:
		e.putBit(1, p[2])
		e.putBit(1, p[3])
		e.putBit(0, p[6])
		e.putBit(1, p[7])
		d := absV - 7
		e.putBit((d>>1)&1, 165)
		e.putBit(d&1, 145)
	default: // 11..18 (cat 3)
		e.putBit(1, p[2])
		e.putBit(1, p[3])
		e.putBit(1, p[6])
		e.putBit(0, p[8])
		e.putBit(0, p[9])
		d := absV - 11
		for i, tp := range kCat3456[0] {
			e.putBit((d>>uint(2-i))&1, tp)
		}
	}
	if val < 0 {
		e.putBit(1, 0x80)
	} else {
		e.putBit(0, 0x80)
	}
	// EOB at coefficient first+1.
	e.putBit(0, prob[kBands[first+1]][nextCtx][0])
}

// craftVP8LfDelta builds a 32x16 (2x1 MB) VP8 keyframe with either i16x16 or
// i4x4 macroblocks, a sharp luma step across the MB boundary (controlled by
// baseQ and mb1DC), and optional loop-filter ref/mode deltas.
func craftVP8LfDelta(level int, useDelta bool, refD0, modeD0 int, i4x4 bool, baseQ, mb1DC int) []byte {
	p0 := newBoolEnc()
	p0.putBit(0, 0x80) // color space
	p0.putBit(0, 0x80) // clamping
	p0.putBit(0, 0x80) // useSegment = false
	p0.putBit(0, 0x80) // simple = false (normal filter)
	p0.putValue(level, 6)
	p0.putValue(0, 3) // sharpness = 0
	if useDelta {
		p0.putBit(1, 0x80) // useLfDelta = true
		p0.putBit(1, 0x80) // update = true
		for i := 0; i < 4; i++ {
			if i == 0 && refD0 != 0 {
				p0.putBit(1, 0x80)
				p0.putSignedValue(refD0, 6)
			} else {
				p0.putBit(0, 0x80)
			}
		}
		for i := 0; i < 4; i++ {
			if i == 0 && modeD0 != 0 {
				p0.putBit(1, 0x80)
				p0.putSignedValue(modeD0, 6)
			} else {
				p0.putBit(0, 0x80)
			}
		}
	} else {
		p0.putBit(0, 0x80)
	}
	p0.putValue(0, 2)     // 1 token partition
	p0.putValue(baseQ, 7) // baseQ
	for i := 0; i < 5; i++ {
		p0.putBit(0, 0x80) // no deltaQ
	}
	p0.putBit(0, 0x80) // refresh probs
	for t := 0; t < numTypes; t++ {
		for b := 0; b < numBands; b++ {
			for c := 0; c < numCtx; c++ {
				for pr := 0; pr < numProbas; pr++ {
					p0.putBit(0, coeffUpdateProb[t][b][c][pr])
				}
			}
		}
	}
	p0.putBit(0, 0x80) // useSkip = false

	// Macroblock intra modes for 2x1 MBs.
	for mbx := 0; mbx < 2; mbx++ {
		if !i4x4 {
			p0.putBit(1, 145) // isI4x4 = false
			p0.putBit(0, 156) // DC
			p0.putBit(0, 163)
		} else {
			p0.putBit(0, 145) // isI4x4 = true
			for k := 0; k < 16; k++ {
				p0.putBit(0, bmodeProb[bDC][bDC][0]) // B_DC_PRED
			}
		}
		p0.putBit(0, 142) // UV DC
	}
	part0 := p0.finish()

	// Token partition: MB 0 is flat 128 (all zero residuals); MB 1 gets
	// mb1DC so the MB boundary has a controlled luma step.
	p1 := newBoolEnc()
	for mbx := 0; mbx < 2; mbx++ {
		if !i4x4 {
			dcVal := 0
			if mbx == 1 {
				dcVal = mb1DC
			}
			encodeBlockDC(p1, 1, 0, 0, dcVal)
			// 16 Y1 blocks (AC only, all EOB).
			for b := 0; b < 16; b++ {
				encodeBlockDC(p1, 0, 0, 1, 0)
			}
		} else {
			tnz := uint8(0)
			lnz := uint8(0)
			for y := 0; y < 4; y++ {
				l := lnz & 1
				for x := 0; x < 4; x++ {
					ctx := int(l + tnz&1)
					val := 0
					if mbx == 1 && x == 0 {
						val = mb1DC
					}
					encodeBlockDC(p1, 3, ctx, 0, val)
					l = 0
					if val != 0 {
						l = 1
					}
					tnz = tnz>>1 | l<<7
				}
				tnz >>= 4
				lnz = lnz>>1 | l<<7
			}
		}
		// 8 UV blocks: all EOB.
		for b := 0; b < 8; b++ {
			encodeBlockDC(p1, 2, 0, 0, 0)
		}
	}
	part1 := p1.finish()

	tag := uint32(0) | (0 << 1) | (1 << 4) | (uint32(len(part0)) << 5)
	hdr := []byte{
		byte(tag), byte(tag >> 8), byte(tag >> 16),
		0x9d, 0x01, 0x2a,
		32, 0, // width = 32
		16, 0, // height = 16
	}
	out := append(hdr, part0...)
	return append(out, part1...)
}

// TestLoopFilterDeltas exercises VP8 loop-filter refLfDelta and modeLfDelta
// (which libwebp's encoder never emits) and verifies that the effective
// filter level matches an equivalent stream with explicit loop_filter_level
// for both i16x16 and i4x4 macroblocks, including clamping to [0, 63].
func TestLoopFilterDeltas(t *testing.T) {
	l := common.DefaultLimits()
	cases := []struct {
		name      string
		baseLevel int
		refD0     int
		modeD0    int
		i4x4      bool
		baseQ     int
		mb1DC     int
		wantLevel int // effective level expected
		diffLevel int // baseline level whose output must differ (proves delta took effect)
	}{
		// i16x16 uses refLfDelta[0] only (ignores modeLfDelta[0]): 20 + 10 = 30.
		// baseQ=127, mb1DC=-6 -> step D=29 (5*29=145: filtered at 30 [t2=189], not at 20 [t2=129]).
		{"i16x16_ref_delta", 20, 10, 15, false, 127, -6, 30, 20},
		// i4x4 uses refLfDelta[0] + modeLfDelta[0]: 20 + 10 + 10 = 40.
		// baseQ=70, mb1DC=-5 -> step D=41 (5*41=205: filtered at 40 [t2=249], not at 30 [t2=189]).
		{"i4x4_ref_and_mode_delta", 20, 10, 10, true, 70, -5, 40, 30},
		// Negative delta clamps to 0 (disables filtering).
		// baseQ=100, mb1DC=-4 -> step D=12 (5*12=60: filtered at 15 [t2=99], not at 0).
		{"clamp_zero", 15, -25, 0, false, 100, -4, 0, 15},
		// Positive delta clamps to 63.
		// baseQ=127, mb1DC=-14 -> step D=69 (5*69=345: filtered at 63 [t2=387], not at 50 [t2=309]).
		{"clamp_63", 50, 25, 0, false, 127, -14, 63, 50},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			deltaStream := craftVP8LfDelta(tc.baseLevel, true, tc.refD0, tc.modeD0, tc.i4x4, tc.baseQ, tc.mb1DC)
			got, d, err := decode(deltaStream, l, nil)
			if err != nil || got == nil {
				t.Fatalf("delta decode failed: %v", err)
			}
			if !d.useLfDelta || d.refLfDelta[0] != tc.refD0 || d.modeLfDelta[0] != tc.modeD0 {
				t.Fatalf("parsed deltas: use=%v ref=%v mode=%v, want true %d %d",
					d.useLfDelta, d.refLfDelta[0], d.modeLfDelta[0], tc.refD0, tc.modeD0)
			}
			wantStream := craftVP8LfDelta(tc.wantLevel, false, 0, 0, tc.i4x4, tc.baseQ, tc.mb1DC)
			want, _, err := decode(wantStream, l, nil)
			if err != nil || want == nil {
				t.Fatalf("want decode failed: %v", err)
			}
			if !bytes.Equal(got.Y, want.Y) || !bytes.Equal(got.U, want.U) || !bytes.Equal(got.V, want.V) {
				t.Fatalf("output with deltas differs from explicit level %d", tc.wantLevel)
			}
			diffStream := craftVP8LfDelta(tc.diffLevel, false, 0, 0, tc.i4x4, tc.baseQ, tc.mb1DC)
			diff, _, err := decode(diffStream, l, nil)
			if err != nil || diff == nil {
				t.Fatalf("diff decode failed: %v", err)
			}
			if bytes.Equal(got.Y, diff.Y) {
				t.Fatalf("delta output unexpectedly identical to level %d (delta had no observable effect)", tc.diffLevel)
			}
		})
	}
}

// TestDump prints header parameters of the files in $VP8_DUMP (dev aid).
func TestDump(t *testing.T) {
	for _, p := range filepath.SplitList(os.Getenv("VP8_DUMP")) {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range vp8Chunks(b) {
			_, d, err := decode(c, common.DefaultLimits(), nil)
			if d == nil {
				t.Fatalf("%s: %v", p, err)
			}
			t.Logf("%s: filter %d sharp %d parts %d seg %v/%v skip %v err %v", p, d.filterType, d.sharpness, d.partMask+1, d.useSegment, d.updateMap, d.useSkip, err)
		}
	}
}

func FuzzVP8(f *testing.F) {
	for _, c := range corpus(f) {
		if len(c) <= 8<<10 {
			f.Add(c)
		}
	}
	l := common.Limits{MaxPixels: 1 << 22, MaxWidth: 4096, MaxHeight: 4096}.Normalize()
	f.Fuzz(func(t *testing.T, data []byte) {
		fuzzcheck.Run(t, func() {
			fr, err := Decode(data, l)
			if fr == nil {
				if err == nil {
					t.Fatal("nil frame without error")
				}
				return
			}
			if fr.Rows <= 0 || fr.Rows > fr.Height {
				t.Fatalf("rows %d of %d", fr.Rows, fr.Height)
			}
			fr.ToImage(nil, true)
			fr.ToImage(make([]byte, fr.Width*fr.Height), false)
		}, data)
	})
}
