package ot

import (
	"encoding/binary"
	"testing"
)

type vrt2FakeFuncs struct{}

func (vrt2FakeFuncs) NominalGlyph(r rune) (uint16, bool) {
	switch r {
	case 'A':
		return 34, true
	case '「':
		return 10, true
	}
	return 1, true
}
func (vrt2FakeFuncs) Advance(g uint16) float64 { return 600 }

// Build a minimal GSUB table where:
// - feature 'vert' -> lookup 0 (SingleSubst: gid 10 -> 20)
// - feature 'vrt2' -> lookup 0 + lookup 1 (SingleSubst: gid 34 'A' -> 99 rotated 'A')
func buildVrt2GSUB() []byte {
	var b []byte
	u16 := func(v uint16) { b = binary.BigEndian.AppendUint16(b, v) }
	u32 := func(v uint32) { b = binary.BigEndian.AppendUint32(b, v) }
	patch16 := func(pos int, v uint16) { binary.BigEndian.PutUint16(b[pos:], v) }

	// GSUB v1.0 header
	u32(0x00010000)
	slOffPos := len(b)
	u16(0)
	flOffPos := len(b)
	u16(0)
	llOffPos := len(b)
	u16(0)

	// ScriptList: 1 script DFLT with default LangSys referencing features 0 ('vert') and 1 ('vrt2')
	slOff := len(b)
	patch16(slOffPos, uint16(slOff))
	u16(1) // scriptCount
	b = append(b, 'D', 'F', 'L', 'T')
	u16(8) // Script offset from slOff
	// Script table at slOff+8
	u16(4) // defaultLangSys offset from script table
	u16(0) // langSysCount
	// LangSys at slOff+12
	u16(0)      // lookupOrder
	u16(0xFFFF) // requiredFeatureIndex
	u16(2)      // featureIndexCount
	u16(0)      // vert
	u16(1)      // vrt2

	// FeatureList: 2 features: 0='vert' (lookup 0), 1='vrt2' (lookups 0, 1)
	flOff := len(b)
	patch16(flOffPos, uint16(flOff))
	u16(2) // featureCount
	b = append(b, 'v', 'e', 'r', 't')
	f0Pos := len(b)
	u16(0)
	b = append(b, 'v', 'r', 't', '2')
	f1Pos := len(b)
	u16(0)
	// Feature 0: vert -> [0]
	patch16(f0Pos, uint16(len(b)-flOff))
	u16(0)
	u16(1)
	u16(0)
	// Feature 1: vrt2 -> [0, 1]
	patch16(f1Pos, uint16(len(b)-flOff))
	u16(0)
	u16(2)
	u16(0)
	u16(1)

	// LookupList: 2 SingleSubst format 2 lookups
	llOff := len(b)
	patch16(llOffPos, uint16(llOff))
	u16(2)
	l0Pos := len(b)
	u16(0)
	l1Pos := len(b)
	u16(0)

	addSingle := func(pos int, from, to uint16) {
		lo := len(b)
		patch16(pos, uint16(lo-llOff))
		u16(1) // LookupType SingleSubst
		u16(0) // LookupFlag
		u16(1) // SubTableCount
		u16(8) // Subtable offset from lo
		// SingleSubstFormat2 at lo+8
		u16(2)  // substFormat
		u16(8)  // coverageOffset from subtable
		u16(1)  // glyphCount
		u16(to) // substituteGlyphIDs[0]
		// CoverageFormat1 at lo+16
		u16(1)    // coverageFormat
		u16(1)    // glyphCount
		u16(from) // glyphArray[0]
	}
	addSingle(l0Pos, 10, 20)
	addSingle(l1Pos, 34, 99)
	return b
}

func TestVerticalAlternates(t *testing.T) {
	f := New(nil, buildVrt2GSUB(), nil)
	for _, tc := range []struct {
		name     string
		features []FeatureSetting
		bracket  uint16
	}{
		{"default", nil, 20},
		{"disabled", []FeatureSetting{{Tag: "vert", Value: 0}}, 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			buf := &Buffer{}
			buf.AddRune('A', 0)
			buf.AddRune('「', 1)
			if err := f.Shape(vrt2FakeFuncs{}, buf, Params{Script: "Latn", Vertical: true, Features: tc.features}); err != nil {
				t.Fatal(err)
			}
			if len(buf.Info) != 2 || buf.Info[0].Glyph != 34 || buf.Info[0].VerticalForm() || buf.Info[1].Glyph != tc.bracket || buf.Info[1].VerticalForm() != (tc.bracket == 20) {
				t.Errorf("expected upright A and bracket %d, got %+v", tc.bracket, buf.Info)
			}
		})
	}
}
