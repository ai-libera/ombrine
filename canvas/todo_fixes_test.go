package canvas

import (
	"testing"

	"browser/css"
)

func TestColor4Serialization(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"lab(50 40 30)", "lab(50 40 30)"},
		{"lab(50 40 30 / 0.5)", "lab(50 40 30 / 0.5)"},
		{"oklch(0.7 0.15 200)", "oklch(0.7 0.15 200)"},
		{"oklch(0.7 0.15 200 / 0.25)", "oklch(0.7 0.15 200 / 0.25)"},
		{"color(display-p3 1 0 0)", "color(display-p3 1 0 0)"},
		{"color(srgb 0.5 0 0.5)", "color(srgb 0.5 0 0.5)"},
		{"color(srgb 0.5 0 0.5 / 0.5)", "color(srgb 0.5 0 0.5 / 0.5)"},
		// Legacy sRGB colors keep #rrggbb / rgba() serialization.
		{"#0f0", "#00ff00"},
		{"rgb(0, 255, 0)", "#00ff00"},
		{"rgba(0, 255, 0, 0.5)", "rgba(0, 255, 0, 0.5)"},
	}
	for _, tc := range cases {
		c := newCtx(10, 10)
		c.SetFillStyleString(tc.in)
		if got := c.FillStyle(); got != tc.want {
			t.Errorf("fillStyle(%q) = %v, want %q", tc.in, got, tc.want)
		}
		c.SetStrokeStyleString(tc.in)
		if got := c.StrokeStyle(); got != tc.want {
			t.Errorf("strokeStyle(%q) = %v, want %q", tc.in, got, tc.want)
		}
		c.SetShadowColor(tc.in)
		if got := c.ShadowColor(); got != tc.want {
			t.Errorf("shadowColor(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	// currentcolor resolving to a non-legacy element color keeps its space.
	col, ok := css.ParseColor("lab(50 40 30)")
	if !ok {
		t.Fatal("css.ParseColor(lab(50 40 30)) failed")
	}
	c := newCtx(10, 10)
	c.SetElementStyle(ElementStyle{Color: col})
	c.SetFillStyleString("currentcolor")
	if got := c.FillStyle(); got != "lab(50 40 30)" {
		t.Errorf("fillStyle(currentcolor→lab) = %v, want %q", got, "lab(50 40 30)")
	}
}

func TestGlobalCompositeOperationRejectsNormal(t *testing.T) {
	c := newCtx(10, 10)
	c.SetGlobalCompositeOperation("xor")
	for _, bad := range []string{"normal", "plus-lighter", "plus-darker"} {
		c.SetGlobalCompositeOperation(bad)
		if got := c.GlobalCompositeOperation(); got != "xor" {
			t.Errorf("SetGlobalCompositeOperation(%q) accepted, got %q", bad, got)
		}
	}
}

func TestFontVariantCapsSmallCaps(t *testing.T) {
	c := newCtx(200, 80)
	c.SetFont("40px sans-serif")
	normLower := c.MeasureText("abc")
	normUpper := c.MeasureText("ABC")

	// small-caps: lowercase letters become small capitals, distinct from normal lowercase.
	c.SetFontVariantCaps("small-caps")
	scLower := c.MeasureText("abc")
	scUpper := c.MeasureText("ABC")

	// Render normal vs small-caps "abc" and verify pixels differ.
	cNorm := newCtx(200, 80)
	cNorm.SetFont("40px sans-serif")
	cNorm.FillText("abc", 10, 60)

	cSC := newCtx(200, 80)
	cSC.SetFont("small-caps 40px sans-serif")
	cSC.FillText("abc", 10, 60)

	diffPx := 0
	for i := range cNorm.Bitmap().Pix {
		if cNorm.Bitmap().Pix[i] != cSC.Bitmap().Pix[i] {
			diffPx++
		}
	}
	if diffPx == 0 {
		t.Errorf("small-caps FillText rendered identically to normal lowercase")
	}
	// Uppercase letters stay full size in small-caps.
	if !near2(scUpper.Width, normUpper.Width, 0.5) {
		t.Errorf("small-caps uppercase width = %v, want %v", scUpper.Width, normUpper.Width)
	}
	// In all-small-caps, uppercase letters shrink (synthesized at 0.7x or c2sc).
	c.SetFontVariantCaps("all-small-caps")
	ascUpper := c.MeasureText("ABC")
	if !(ascUpper.ActualBoundingBoxAscent < normUpper.ActualBoundingBoxAscent*0.85) {
		t.Errorf("all-small-caps ABC ascent = %v, want < 85%% of normal %v (scLower=%v normLower=%v)",
			ascUpper.ActualBoundingBoxAscent, normUpper.ActualBoundingBoxAscent, scLower.ActualBoundingBoxAscent, normLower.ActualBoundingBoxAscent)
	}
	// unicase: uppercase shrinks while lowercase stays normal.
	c.SetFontVariantCaps("unicase")
	uniUpper := c.MeasureText("ABC")
	uniLower := c.MeasureText("abc")
	if !(uniUpper.ActualBoundingBoxAscent < normUpper.ActualBoundingBoxAscent*0.85) {
		t.Errorf("unicase ABC ascent = %v, want < 85%% of normal %v", uniUpper.ActualBoundingBoxAscent, normUpper.ActualBoundingBoxAscent)
	}
	if !near2(uniLower.Width, normLower.Width, 0.5) {
		t.Errorf("unicase abc width = %v, want %v", uniLower.Width, normLower.Width)
	}
	// Invalid UTF-8 bytes under synthesized small-caps must never panic.
	for _, v := range []string{"small-caps", "all-small-caps", "unicase"} {
		c.SetFontVariantCaps(v)
		for _, bad := range []string{"a\xff", "\x80b\xfe", "\xff", "A\xc0"} {
			c.MeasureText(bad)
			c.FillText(bad, 10, 40)
		}
	}
}
