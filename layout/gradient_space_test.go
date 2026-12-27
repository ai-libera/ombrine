package layout

import (
	"testing"

	"browser/css"
)

// CSS Images 4 §3.1 / CSS Color 4 §12 gradient color interpolation spaces
// and hue interpolation methods.
func TestGradientColorInterpolationSpaces(t *testing.T) {
	// 1. Non-legacy stop defaults to oklab (CSS Color 4 / WPT
	// css-color-4-colors-default-to-oklab-gradient.html).
	// Midpoint of red -> green in oklab is bright olive (~173,160,0),
	// whereas in sRGB it is dark olive (128,128,0).
	img := paintDoc(t, reset+`
		<div style="width:200px;height:20px;background:linear-gradient(to right, rgb(255,0,0), color(srgb 0 1 0))"></div>
		<div style="width:200px;height:20px;background:linear-gradient(to right, rgb(255,0,0), rgb(0,255,0))"></div>
		<div style="width:200px;height:20px;background:linear-gradient(to right in hsl longer hue, red, blue)"></div>
		<div style="width:200px;height:20px;background:linear-gradient(to right in hsl longer hue, red, red)"></div>
		<div style="width:200px;height:20px;background:linear-gradient(to right in oklch increasing hue, oklch(0.7 0.2 30), oklch(0.7 0.2 330))"></div>
		<div style="width:200px;height:20px;background:linear-gradient(to right in oklch shorter hue, oklch(0.7 0.2 30), oklch(0.7 0.2 330))"></div>
		<div style="width:200px;height:20px;background:repeating-linear-gradient(to right in hsl longer hue, red 0px, blue 100px)"></div>
		<div style="width:200px;height:20px;background:linear-gradient(to right in hsl longer hue, red, 25%, blue)"></div>
		<div style="width:200px;height:20px;background:linear-gradient(to right in hsl longer hue, red -50%, blue 150%)"></div>
	`, 200, 180)

	// Row 0: default oklab for modern color stop.
	midOklab := rgbAt(img, 100, 10)
	// Row 1: legacy srgb default.
	midLegacy := rgbAt(img, 100, 30)
	assertRGBNear(t, "legacy srgb red->green mid", midLegacy, [3]uint8{128, 128, 0}, 3)
	if midOklab[0] < 160 || midOklab[1] < 145 {
		t.Errorf("non-legacy red->color(srgb 0 1 0) mid = rgb(%d,%d,%d), want bright oklab (~173,160,0), not srgb (128,128,0)",
			midOklab[0], midOklab[1], midOklab[2])
	}

	// Row 2: in hsl longer hue, red(0) -> blue(240) goes through green(120).
	assertRGBNear(t, "hsl longer hue red->blue mid", rgbAt(img, 100, 50), [3]uint8{0, 255, 0}, 4)

	// Row 3: in hsl longer hue, red -> red sweeps full 360° rainbow.
	assertRGBNear(t, "hsl longer hue red->red 1/3 (green)", rgbAt(img, 67, 70), [3]uint8{0, 255, 0}, 8)
	assertRGBNear(t, "hsl longer hue red->red 2/3 (blue)", rgbAt(img, 133, 70), [3]uint8{0, 0, 255}, 8)

	// Row 4 vs Row 5: oklch increasing hue (30->330 goes via 180 cyan-green)
	// vs shorter hue (30->330 goes via 0/360 magenta-red).
	incMid := rgbAt(img, 100, 90)
	shortMid := rgbAt(img, 100, 110)
	if !(incMid[1] > incMid[0]+40) {
		t.Errorf("oklch increasing hue 30->330 mid = rgb(%d,%d,%d), want green/cyan dominant", incMid[0], incMid[1], incMid[2])
	}
	if !(shortMid[0] > shortMid[1]+40) {
		t.Errorf("oklch shorter hue 30->330 mid = rgb(%d,%d,%d), want red/magenta dominant", shortMid[0], shortMid[1], shortMid[2])
	}

	// Row 6: repeating-linear-gradient in hsl longer hue.
	assertRGBNear(t, "repeating hsl longer hue period 1 mid", rgbAt(img, 50, 130), [3]uint8{0, 255, 0}, 6)
	assertRGBNear(t, "repeating hsl longer hue period 2 mid", rgbAt(img, 150, 130), [3]uint8{0, 255, 0}, 6)

	// Row 7: transition hint at 25% in hsl longer hue puts green at x=50.
	assertRGBNear(t, "hint 25% hsl longer hue at 25%", rgbAt(img, 50, 150), [3]uint8{0, 255, 0}, 6)

	// Row 8: out-of-range stops (-50% to 150%) clipped in hsl longer hue:
	// at x=0 (t=0.25 along [-0.5, 1.5]), hue is 60° = yellow (255,255,0).
	assertRGBNear(t, "clipped hsl longer hue at left edge (60° yellow)", rgbAt(img, 0, 170), [3]uint8{255, 255, 0}, 6)
	assertRGBNear(t, "clipped hsl longer hue at mid (120° green)", rgbAt(img, 100, 170), [3]uint8{0, 255, 0}, 6)

	// Radial & conic gradients in hsl longer hue.
	rcImg := paintDoc(t, reset+`
		<div style="width:100px;height:100px;background:radial-gradient(circle closest-side in hsl longer hue, red, blue)"></div>
		<div style="width:100px;height:100px;background:conic-gradient(in hsl longer hue, red, blue)"></div>
	`, 100, 200)
	// Radial: center (50,50), radius 50; pixel (75,50) center (75.5,50.5)
	// is at r=25.505 -> t=0.5101 -> hue 122.4° -> rgb(0,255,10).
	assertRGBNear(t, "radial hsl longer hue mid", rgbAt(rcImg, 75, 50), [3]uint8{0, 255, 10}, 3)
	// Conic: 0deg is top, 180deg is bottom (50,180) -> t=0.5 -> green.
	assertRGBNear(t, "conic hsl longer hue 180deg", rgbAt(rcImg, 50, 180), [3]uint8{0, 255, 0}, 6)
}

func TestGradientStopBudget(t *testing.T) {
	red, blue := css.RGB(255, 0, 0), css.RGB(0, 0, 255)
	for _, tc := range []struct {
		space    string
		from, to float64
		limit    int
	}{
		{"", -219902325555199.94, -219902325555199.9, 8194},
		{"oklab", -219902325555199.94, -219902325555199.9, maxGradSpaceSamples},
		{"hsl", 0, .025, maxGradSpaceSamples},
		{"oklab", 0, .2, maxGradSpaceSamples},
	} {
		stops := gradStops([]css.ColorStop{{Color: red, Pos: css.Pct(tc.from)}, {Color: blue, Pos: css.Pct(tc.to)}}, 1, true, tc.space, "")
		if len(stops) < 2 || len(stops) > tc.limit || stops[0].Offset != 0 || stops[len(stops)-1].Offset != 1 {
			t.Fatalf("%+v: %d stops, want bounded full coverage", tc, len(stops))
		}
		prev := 0.0
		for _, s := range stops {
			if !(s.Offset >= prev && s.Offset <= 1) {
				t.Fatalf("%+v: bad offset %g after %g", tc, s.Offset, prev)
			}
			prev = s.Offset
		}
	}
}

func TestGradientExtensionsAndHints(t *testing.T) {
	a, ok := css.ParseColor("oklch(0.7 0.2 none)")
	b, ok2 := css.ParseColor("oklch(0.7 0.2 120)")
	if !ok || !ok2 {
		t.Fatal("missing component colors did not parse")
	}
	stops := gradStops([]css.ColorStop{{Color: a, Pos: css.Pct(20)}, {Color: b, Pos: css.Pct(80)}}, 1, false, "oklch", "")
	if stops[0].Color != stops[1].Color || stops[1].Offset != .2 {
		t.Fatalf("first stop extension ramps: %v", stops[:2])
	}
	red, blue := css.RGB(255, 0, 0), css.RGB(0, 0, 255)
	for _, h := range []float64{0, 100} {
		stops = gradStops([]css.ColorStop{{Color: red, Pos: css.Pct(0)}, {Hint: true, Pos: css.Pct(h)}, {Color: blue, Pos: css.Pct(100)}}, 1, false, "srgb", "")
		if len(stops) != 3 || stops[1].Offset != h/100 || stops[0].Color != nrgba(red) || stops[2].Color != nrgba(blue) {
			t.Fatalf("coincident hint %g: %v", h, stops)
		}
	}
	stops = gradStops([]css.ColorStop{{Color: red, Pos: css.Pct(0)}, {Color: blue, Pos: css.Pct(50)}}, 1, true, "srgb", "")
	if stops[len(stops)-1].Color != nrgba(blue) {
		t.Error("extra seam at 100%")
	}
}

func TestGradientRadialEndHardStop(t *testing.T) {
	img := paintDoc(t, reset+`
		<div style="width:100px;height:100px;background:radial-gradient(circle closest-side in oklab,red,blue 100%,green 100%)"></div>
		<div style="width:100px;height:100px;background:radial-gradient(circle closest-side,oklch(0.6 0.2 250) 100%,transparent 100%),yellow"></div>
	`, 100, 200)
	assertRGBNear(t, "outside", rgbAt(img, 1, 1), [3]uint8{0, 128, 0}, 1)
	assertRGBNear(t, "transparent outside", rgbAt(img, 1, 101), [3]uint8{255, 255, 0}, 1)
	if rgbAt(img, 50, 150) == [3]uint8{255, 255, 0} {
		t.Error("missing opaque center")
	}
}

func TestGradientRoundedHint(t *testing.T) {
	red, blue := css.RGB(255, 0, 0), css.RGB(0, 0, 255)
	// Subtracting the negative start rounds the hint up to the end.
	stops := gradStops([]css.ColorStop{
		{Color: red, Pos: css.Pct(-100)},
		{Hint: true, Pos: css.Pct(49.999999999999994)},
		{Color: blue, Pos: css.Pct(50)},
	}, 1, false, "oklab", "")
	if stops[0].Color != nrgba(red) || stops[len(stops)-1].Color != nrgba(blue) {
		t.Errorf("rounded hint endpoints = %v, %v", stops[0], stops[len(stops)-1])
	}
}

func TestGradientUniformEndHardStop(t *testing.T) {
	red, blue := css.RGB(255, 0, 0), css.RGB(0, 0, 255)
	ss := make([]resolvedStop, 800)
	for i := range ss {
		ss[i] = resolvedStop{pos: float64(i) / 799, col: red}
	}
	ss = append(ss, resolvedStop{pos: 1, col: blue})
	stops := sampleGradient(ss, false, "srgb", "")
	if len(stops) > maxGradSpaceSamples || stops[len(stops)-1].Color != nrgba(blue) {
		t.Errorf("got %d stops ending with %v", len(stops), stops[len(stops)-1])
	}
}
