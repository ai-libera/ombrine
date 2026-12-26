package style

import (
	"testing"

	"browser/css"
	"browser/html"
)

func TestForcedDarkSharesUntouchedGroups(t *testing.T) {
	doc := html.ParseString(`<!DOCTYPE html><style>
		.card { width: 100px; margin: 10px; border: 1px solid #ccc; display: flex; color: #111; }
	</style><body><div class=card id=a>one</div><div class=card id=b>two</div></body>`, html.ParseOptions{})

	// Compute base styles without forced dark first.
	rBase := NewResolver(doc)
	baseA := rBase.Style(doc.GetElementByID("a"))

	// Apply darken directly via ForcedDark resolver and via PostCompute.
	rDark := NewResolver(doc)
	rDark.ForcedDark = true
	darkA := rDark.Style(doc.GetElementByID("a"))
	darkB := rDark.Style(doc.GetElementByID("b"))

	if darkA.Color == baseA.Color {
		t.Fatalf("expected ForcedDark to remap dark text color %v", darkA.Color)
	}
	// Untouched reset sub-groups and RareResetStyle must be shared between
	// elements with the same cascade inputs, not freshly copied by Clone().
	if darkA.BoxResetStyle != darkB.BoxResetStyle {
		t.Errorf("ForcedDark did not share BoxResetStyle between identical cards")
	}
	if darkA.SpacingResetStyle != darkB.SpacingResetStyle {
		t.Errorf("ForcedDark did not share SpacingResetStyle between identical cards")
	}
	if darkA.BorderResetStyle != darkB.BorderResetStyle {
		t.Errorf("ForcedDark did not share BorderResetStyle between identical cards")
	}
	if darkA.FlexResetStyle != darkB.FlexResetStyle {
		t.Errorf("ForcedDark did not share FlexResetStyle between identical cards")
	}
	if darkA.MiscResetStyle != darkB.MiscResetStyle {
		t.Errorf("ForcedDark did not share MiscResetStyle between identical cards")
	}
	if darkA.RareResetStyle != darkB.RareResetStyle {
		t.Errorf("ForcedDark did not share RareResetStyle between identical cards")
	}

	// PostCompute must share untouched groups with its input and not mutate it.
	savedColor := baseA.Color
	savedBg := baseA.BackgroundColor
	post := rDark.PostCompute(doc.GetElementByID("a"), baseA)
	if post.BoxResetStyle != baseA.BoxResetStyle {
		t.Errorf("PostCompute(ForcedDark) did not share BoxResetStyle with input")
	}
	if post.RareResetStyle != baseA.RareResetStyle {
		t.Errorf("PostCompute(ForcedDark) did not share RareResetStyle with input")
	}
	if baseA.Color != savedColor || baseA.BackgroundColor != savedBg {
		t.Errorf("PostCompute(ForcedDark) mutated input style")
	}
	if err := css.CheckInitialStyle(); err != nil {
		t.Fatal(err)
	}
}

func TestForcedColorsSharesUntouchedGroups(t *testing.T) {
	doc := html.ParseString(`<!DOCTYPE html><style>
		.card { width: 100px; margin: 10px; border: 1px solid #ccc; display: flex; color: #111; background: #eee; }
	</style><body><div class=card id=a>one</div><div class=card id=b>two</div></body>`, html.ParseOptions{})

	rBase := NewResolver(doc)
	baseA := rBase.Style(doc.GetElementByID("a"))

	rFC := NewResolver(doc)
	rFC.ForcedColors = true
	fcA := rFC.Style(doc.GetElementByID("a"))
	fcB := rFC.Style(doc.GetElementByID("b"))

	if fcA.BoxResetStyle != fcB.BoxResetStyle {
		t.Errorf("ForcedColors did not share BoxResetStyle between identical cards")
	}
	if fcA.SpacingResetStyle != fcB.SpacingResetStyle {
		t.Errorf("ForcedColors did not share SpacingResetStyle between identical cards")
	}
	if fcA.BorderResetStyle != fcB.BorderResetStyle {
		t.Errorf("ForcedColors did not share BorderResetStyle between identical cards")
	}
	if fcA.FlexResetStyle != fcB.FlexResetStyle {
		t.Errorf("ForcedColors did not share FlexResetStyle between identical cards")
	}
	if fcA.MiscResetStyle != fcB.MiscResetStyle {
		t.Errorf("ForcedColors did not share MiscResetStyle between identical cards")
	}
	if fcA.RareResetStyle != fcB.RareResetStyle {
		t.Errorf("ForcedColors did not share RareResetStyle between identical cards")
	}

	// ForcedColorsPass must not mutate baseA and must share untouched groups.
	savedColor := baseA.Color
	savedBg := baseA.BackgroundColor
	post := rFC.ForcedColorsPass(doc.GetElementByID("a"), baseA, nil)
	if post.BoxResetStyle != baseA.BoxResetStyle {
		t.Errorf("ForcedColorsPass did not share BoxResetStyle with input")
	}
	if post.RareResetStyle != baseA.RareResetStyle {
		t.Errorf("ForcedColorsPass did not share RareResetStyle with input")
	}
	if baseA.Color != savedColor || baseA.BackgroundColor != savedBg {
		t.Errorf("ForcedColorsPass mutated input style")
	}
	if err := css.CheckInitialStyle(); err != nil {
		t.Fatal(err)
	}
}

func TestForcedDarkAndColorsRemapSVGRareColors(t *testing.T) {
	doc := html.ParseString(`<!DOCTYPE html><style>
		#st { stop-color: rgb(10, 20, 30); }
		#fl { flood-color: rgb(20, 30, 40); }
	</style><body><svg><defs><linearGradient><stop id=st /></linearGradient><filter><feFlood id=fl /></filter></defs></svg></body>`, html.ParseOptions{})

	st := doc.GetElementByID("st")
	fl := doc.GetElementByID("fl")

	rDark := NewResolver(doc)
	rDark.ForcedDark = true
	darkSt := rDark.Style(st)
	darkFl := rDark.Style(fl)
	if brightness(darkSt.StopColor) < 180 {
		t.Errorf("SVG stop-color not lightened in ForcedDark: %v", darkSt.StopColor)
	}
	if brightness(darkFl.FloodColor) < 180 {
		t.Errorf("SVG flood-color not lightened in ForcedDark: %v", darkFl.FloodColor)
	}

	rFC := NewResolver(doc)
	rFC.ForcedColors = true
	fcSt := rFC.Style(st)
	if fcSt.StopColor != css.DefaultForcedPalette.CanvasText {
		t.Errorf("SVG stop-color not forced in ForcedColors: %v, want %v", fcSt.StopColor, css.DefaultForcedPalette.CanvasText)
	}
	if err := css.CheckInitialStyle(); err != nil {
		t.Fatal(err)
	}
}
