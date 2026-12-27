package css

import "testing"

func TestInterpolateSizeFixedEndpoint(t *testing.T) {
	a, b := interpStyles(t, "interpolate-size:allow-keywords;width:auto", "interpolate-size:allow-keywords;width:90px")
	for _, p := range []float64{0, 1} {
		from, to := a, b
		if p == 0 {
			from, to = b, a
		}
		out := to.Clone()
		InterpolateProperty("width", from, to, out, p)
		if got := out.GetPropertyValue("width"); got != "90px" {
			t.Errorf("progress %g: got %s", p, got)
		}
	}
}
