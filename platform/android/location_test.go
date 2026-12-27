//go:build linux || ios

package android

import (
	"browser/platform/location"
	"math"
	"testing"
)

func TestLocationStream(t *testing.T) {
	var got []int
	s := locationStreams{active: map[uint32]func(location.Fix, int){7: func(f location.Fix, code int) {
		got = append(got, code)
		if code == 0 && (f.Longitude != 12 || f.Heading != nil || f.Speed == nil || *f.Speed != 5) {
			t.Errorf("position %+v", f)
		}
	}}}
	e := new(enc).u32(1).u32(7).u64(123)
	for _, n := range []float64{50, 12, 10, 20, 2, math.NaN(), 5} {
		e.u64(math.Float64bits(n))
	}
	for i := range e.b {
		s.receive(sPosition, e.b[:i])
	}
	s.receive(sPosition, e.b)
	s.receive(sLocationError, new(enc).u32(1).u32(7).u32(1).b)
	s.receive(sPosition, e.b)
	if len(got) != 2 || got[0] != 0 || got[1] != 1 {
		t.Fatal(got)
	}
}
