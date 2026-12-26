package jpeg

import "browser/imagecodec/internal/common"

const lutBits = 9

// huffTable is a decoding table for one canonical Huffman code.
type huffTable struct {
	// lut maps the next lutBits bits to (codeLength<<8 | value); a zero
	// entry means the code is longer than lutBits.
	lut     [1 << lutBits]uint16
	maxcode [17]int32 // largest code of each length, -1 if none
	mincode [17]int32 // smallest code of each length
	valptr  [17]int32 // index into vals of the first code of each length
	vals    [256]uint8
	defined bool
}

// build constructs the table from the DHT counts (per length 1..16) and
// symbol values. It rejects oversubscribed code spaces.
func (t *huffTable) build(counts [16]int, vals []byte, isDC bool) error {
	total := 0
	for _, c := range counts {
		total += c
	}
	if total > 256 || total != len(vals) {
		return common.Errorf(common.ErrFormat, "jpeg: bad Huffman table size")
	}
	*t = huffTable{}
	copy(t.vals[:], vals)
	if isDC {
		for _, v := range vals {
			if v > 15 {
				return common.Errorf(common.ErrFormat, "jpeg: bad DC Huffman symbol %d", v)
			}
		}
	}
	code := int32(0)
	k := int32(0)
	for l := 1; l <= 16; l++ {
		n := int32(counts[l-1])
		if n == 0 {
			t.maxcode[l] = -1
		} else {
			t.valptr[l] = k
			t.mincode[l] = code
			// All codes of this length must fit in l bits. (The spec
			// reserves the all-ones code; we tolerate it like many
			// decoders since it is harmless.)
			if code+n > int32(1)<<uint(l) {
				return common.Errorf(common.ErrFormat, "jpeg: oversubscribed Huffman table")
			}
			for i := int32(0); i < n; i++ {
				if l <= lutBits {
					// Fill every LUT entry whose top l bits equal code.
					shift := uint(lutBits - l)
					base := (code + i) << shift
					e := uint16(l)<<8 | uint16(t.vals[k+i])
					for j := int32(0); j < 1<<shift; j++ {
						idx := base + j
						if idx >= 0 && idx < 1<<lutBits {
							t.lut[idx] = e
						}
					}
				}
			}
			code += n
			k += n
			t.maxcode[l] = code - 1
		}
		code <<= 1
	}
	t.defined = true
	return nil
}

// Standard Huffman tables from ITU-T T.81 Annex K.3 (Tables K.3–K.6).
// UVC webcam MJPEG frames omit DHT segments and assume these tables.
var (
	stdDC [2]huffTable
	stdAC [2]huffTable
)

func init() {
	dcLumaBits := [16]int{0, 1, 5, 1, 1, 1, 1, 1, 1}
	dcChromaBits := [16]int{0, 3, 1, 1, 1, 1, 1, 1, 1, 1, 1}
	dcVals := []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}
	acLumaBits := [16]int{0, 2, 1, 3, 3, 2, 4, 3, 5, 5, 4, 4, 0, 0, 1, 0x7d}
	acLumaVals := []byte{
		0x01, 0x02, 0x03, 0x00, 0x04, 0x11, 0x05, 0x12, 0x21, 0x31, 0x41, 0x06, 0x13, 0x51, 0x61, 0x07,
		0x22, 0x71, 0x14, 0x32, 0x81, 0x91, 0xa1, 0x08, 0x23, 0x42, 0xb1, 0xc1, 0x15, 0x52, 0xd1, 0xf0,
		0x24, 0x33, 0x62, 0x72, 0x82, 0x09, 0x0a, 0x16, 0x17, 0x18, 0x19, 0x1a, 0x25, 0x26, 0x27, 0x28,
		0x29, 0x2a, 0x34, 0x35, 0x36, 0x37, 0x38, 0x39, 0x3a, 0x43, 0x44, 0x45, 0x46, 0x47, 0x48, 0x49,
		0x4a, 0x53, 0x54, 0x55, 0x56, 0x57, 0x58, 0x59, 0x5a, 0x63, 0x64, 0x65, 0x66, 0x67, 0x68, 0x69,
		0x6a, 0x73, 0x74, 0x75, 0x76, 0x77, 0x78, 0x79, 0x7a, 0x83, 0x84, 0x85, 0x86, 0x87, 0x88, 0x89,
		0x8a, 0x92, 0x93, 0x94, 0x95, 0x96, 0x97, 0x98, 0x99, 0x9a, 0xa2, 0xa3, 0xa4, 0xa5, 0xa6, 0xa7,
		0xa8, 0xa9, 0xaa, 0xb2, 0xb3, 0xb4, 0xb5, 0xb6, 0xb7, 0xb8, 0xb9, 0xba, 0xc2, 0xc3, 0xc4, 0xc5,
		0xc6, 0xc7, 0xc8, 0xc9, 0xca, 0xd2, 0xd3, 0xd4, 0xd5, 0xd6, 0xd7, 0xd8, 0xd9, 0xda, 0xe1, 0xe2,
		0xe3, 0xe4, 0xe5, 0xe6, 0xe7, 0xe8, 0xe9, 0xea, 0xf1, 0xf2, 0xf3, 0xf4, 0xf5, 0xf6, 0xf7, 0xf8,
		0xf9, 0xfa,
	}
	acChromaBits := [16]int{0, 2, 1, 2, 4, 4, 3, 4, 7, 5, 4, 4, 0, 1, 2, 0x77}
	acChromaVals := []byte{
		0x00, 0x01, 0x02, 0x03, 0x11, 0x04, 0x05, 0x21, 0x31, 0x06, 0x12, 0x41, 0x51, 0x07, 0x61, 0x71,
		0x13, 0x22, 0x32, 0x81, 0x08, 0x14, 0x42, 0x91, 0xa1, 0xb1, 0xc1, 0x09, 0x23, 0x33, 0x52, 0xf0,
		0x15, 0x62, 0x72, 0xd1, 0x0a, 0x16, 0x24, 0x34, 0xe1, 0x25, 0xf1, 0x17, 0x18, 0x19, 0x1a, 0x26,
		0x27, 0x28, 0x29, 0x2a, 0x35, 0x36, 0x37, 0x38, 0x39, 0x3a, 0x43, 0x44, 0x45, 0x46, 0x47, 0x48,
		0x49, 0x4a, 0x53, 0x54, 0x55, 0x56, 0x57, 0x58, 0x59, 0x5a, 0x63, 0x64, 0x65, 0x66, 0x67, 0x68,
		0x69, 0x6a, 0x73, 0x74, 0x75, 0x76, 0x77, 0x78, 0x79, 0x7a, 0x82, 0x83, 0x84, 0x85, 0x86, 0x87,
		0x88, 0x89, 0x8a, 0x92, 0x93, 0x94, 0x95, 0x96, 0x97, 0x98, 0x99, 0x9a, 0xa2, 0xa3, 0xa4, 0xa5,
		0xa6, 0xa7, 0xa8, 0xa9, 0xaa, 0xb2, 0xb3, 0xb4, 0xb5, 0xb6, 0xb7, 0xb8, 0xb9, 0xba, 0xc2, 0xc3,
		0xc4, 0xc5, 0xc6, 0xc7, 0xc8, 0xc9, 0xca, 0xd2, 0xd3, 0xd4, 0xd5, 0xd6, 0xd7, 0xd8, 0xd9, 0xda,
		0xe2, 0xe3, 0xe4, 0xe5, 0xe6, 0xe7, 0xe8, 0xe9, 0xea, 0xf2, 0xf3, 0xf4, 0xf5, 0xf6, 0xf7, 0xf8,
		0xf9, 0xfa,
	}
	if err := stdDC[0].build(dcLumaBits, dcVals, true); err != nil {
		panic(err)
	}
	if err := stdDC[1].build(dcChromaBits, dcVals, true); err != nil {
		panic(err)
	}
	if err := stdAC[0].build(acLumaBits, acLumaVals, false); err != nil {
		panic(err)
	}
	if err := stdAC[1].build(acChromaBits, acChromaVals, false); err != nil {
		panic(err)
	}
}

// bitReader reads entropy-coded bits, removing 0xFF00 byte stuffing. When
// it reaches a marker or the end of the data, it supplies zero bits (as
// libjpeg does) and records why.
type bitReader struct {
	data    []byte
	pos     int
	acc     uint64
	n       uint // valid bits in acc (right-aligned)
	pad     uint // how many of the low bits of acc are synthetic zero padding
	marker  bool // stopped at a marker; pos points at its 0xFF
	eof     bool // ran out of input
	overrun bool // consumed synthetic padding bits
}

func (br *bitReader) reset(data []byte, pos int) {
	*br = bitReader{data: data, pos: pos}
}

func (br *bitReader) fill() {
	for br.n <= 56 {
		if br.marker || br.eof {
			br.acc <<= 8
			br.n += 8
			br.pad += 8
			continue
		}
		if br.pos >= len(br.data) {
			br.eof = true
			continue
		}
		b := br.data[br.pos]
		if b == 0xFF {
			if br.pos+1 >= len(br.data) {
				br.eof = true
				continue
			}
			if br.data[br.pos+1] != 0x00 {
				br.marker = true
				continue
			}
			br.pos += 2
		} else {
			br.pos++
		}
		br.acc = br.acc<<8 | uint64(b)
		br.n += 8
	}
}

func (br *bitReader) consume(l uint) {
	if l > br.n {
		l = br.n
	}
	br.n -= l
	if br.n < br.pad {
		br.pad = br.n
		br.overrun = true
	}
}

// bits returns the next l (0..16) bits.
func (br *bitReader) bits(l uint) int32 {
	if l == 0 {
		return 0
	}
	if br.n < 16 {
		br.fill()
	}
	v := int32((br.acc >> (br.n - l)) & (1<<l - 1))
	br.consume(l)
	return v
}

func (br *bitReader) bit() bool {
	if br.n < 1 {
		br.fill()
	}
	v := (br.acc>>(br.n-1))&1 != 0
	br.consume(1)
	return v
}

// receiveExtend reads s bits and sign-extends per JPEG F.2.2.1.
func (br *bitReader) receiveExtend(s uint) int32 {
	if s == 0 {
		return 0
	}
	if s > 16 {
		s = 16
	}
	v := br.bits(s)
	if v < int32(1)<<(s-1) {
		v += (int32(-1) << s) + 1
	}
	return v
}

// decode reads one Huffman-coded symbol. Invalid codes yield 0.
func (br *bitReader) decode(t *huffTable) int {
	if br.n < 16 {
		br.fill()
	}
	peek := (br.acc >> (br.n - lutBits)) & (1<<lutBits - 1)
	if e := t.lut[peek]; e != 0 {
		br.consume(uint(e >> 8))
		return int(e & 0xff)
	}
	for l := uint(lutBits + 1); l <= 16; l++ {
		code := int32((br.acc >> (br.n - l)) & (1<<l - 1))
		if code <= t.maxcode[l] {
			br.consume(l)
			return int(t.vals[(t.valptr[l]+code-t.mincode[l])&0xff])
		}
	}
	// Corrupt data: skip the bits like libjpeg and return 0.
	br.consume(16)
	return 0
}
