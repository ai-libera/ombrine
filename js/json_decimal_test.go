package js

import (
	"math"
	"strconv"
	"testing"
)

func TestJSONDecimalRounding(t *testing.T) {
	rt := New()
	for _, s := range []string{"-0", "-0.00", "0.1", "-123.25", "0.00000000000001", "99999999999999.9", "999999999999999.9", "123456789012345678901234.567", "-0.25e-20", "0.123456789123456789"} {
		want, _ := strconv.ParseFloat(s, 64)
		v, err := rt.JSONParse(s)
		if err != nil || !v.IsNumber() || math.Float64bits(v.Float()) != math.Float64bits(want) {
			t.Errorf("%s: got %v, %v, want %v", s, v, err, want)
		}
	}
	for _, s := range []string{"-", "00", "-01.5", "-.2", "1.", "1.e3", "1.5e+"} {
		if _, err := rt.JSONParse(s); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
}
