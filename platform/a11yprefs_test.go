package platform

import (
	"image/color"
	"testing"
)

func TestAccessibilityEnvOverrides(t *testing.T) {
	t.Setenv("BROWSER_REDUCED_MOTION", "1")
	t.Setenv("BROWSER_CONTRAST", "more")
	t.Setenv("BROWSER_FORCED_COLORS", "1")
	t.Setenv("BROWSER_REDUCED_TRANSPARENCY", "")
	p, ok := applyAccessibilityEnv(AccessibilityPrefs{}, false)
	if !ok || !p.ReducedMotion || p.Contrast != "more" || !p.HighContrast || !p.ForcedColors || p.ReducedTransparency {
		t.Fatalf("%+v %v", p, ok)
	}
	t.Setenv("BROWSER_FORCED_COLORS", "0")
	t.Setenv("BROWSER_CONTRAST", "no-preference")
	t.Setenv("BROWSER_REDUCED_MOTION", "bogus") // ignored
	in := AccessibilityPrefs{ForcedColors: true, Contrast: "more", HighContrast: true, ReducedMotion: true,
		Palette: &ForcedPalette{Canvas: color.RGBA{A: 255}}}
	p, ok = applyAccessibilityEnv(in, false)
	if !ok || p.ForcedColors || p.Palette != nil || p.Contrast != "" || p.HighContrast || !p.ReducedMotion {
		t.Fatalf("%+v %v", p, ok)
	}
}

func TestAccessibilityPrefsEqual(t *testing.T) {
	a := AccessibilityPrefs{Palette: &ForcedPalette{Canvas: color.RGBA{1, 2, 3, 255}}}
	b := AccessibilityPrefs{Palette: &ForcedPalette{Canvas: color.RGBA{1, 2, 3, 255}}}
	if !a.Equal(b) {
		t.Fatal("equal palettes differ")
	}
	b.TextScale = 1.5
	if a.Equal(b) {
		t.Fatal("ignored text scale")
	}
	a.TextScale = b.TextScale
	if !a.Equal(b) {
		t.Fatal("equal text scales differ")
	}
	b.Palette.Canvas.R = 9
	if a.Equal(b) || a.Equal(AccessibilityPrefs{}) {
		t.Fatal("different prefs equal")
	}
}

func TestTextScaleFromPercent(t *testing.T) {
	for _, tc := range []struct {
		value uint32
		want  float64
	}{{99, 0}, {100, 1}, {150, 1.5}, {225, 2.25}, {226, 0}, {^uint32(0), 0}} {
		if got, ok := textScaleFromPercent(tc.value); got != tc.want || ok != (tc.want != 0) {
			t.Errorf("TextScaleFactor %d: got %g, %v, want %g, %v", tc.value, got, ok, tc.want, tc.want != 0)
		}
	}
}
