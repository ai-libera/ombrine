package canvas

import "testing"

func TestModernColorSerialization(t *testing.T) {
	cases := []struct{ in, want string }{
		{"lab(50 40 30)", "lab(50 40 30)"},
		{"oklab(0.5 0.1 -0.1)", "oklab(0.5 0.1 -0.1)"},
		{"color(srgb 0.5 0 0.5)", "color(srgb 0.5 0 0.5)"},
		{"color(display-p3 1 0 0)", "color(display-p3 1 0 0)"},
		{"color(srgb 0.5 0 0.5 / 0.5)", "color(srgb 0.5 0 0.5 / 0.5)"},
		// Legacy opaque colors still serialize as #rrggbb
		{"rgb(0, 255, 0)", "#00ff00"},
		{"#123456", "#123456"},
	}
	for _, tc := range cases {
		c := newCtx(10, 10)
		c.SetFillStyleString(tc.in)
		if got := c.FillStyle(); got != tc.want {
			t.Errorf("fillStyle = %q -> %v, want %q", tc.in, got, tc.want)
		}
		c.SetStrokeStyleString(tc.in)
		if got := c.StrokeStyle(); got != tc.want {
			t.Errorf("strokeStyle = %q -> %v, want %q", tc.in, got, tc.want)
		}
	}
}
