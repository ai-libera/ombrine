package css

import (
	"math"
	"testing"
)

func TestCalcSizeInterpolationAndComposition(t *testing.T) {
	// 1. calc-size() -> calc-size() interpolation and ResolveCalcSize
	{
		sa, sb := interpStyles(t, "width: calc-size(auto, size)", "width: calc-size(auto, size * 2)")
		if !Interpolable("width", sa, sb) {
			t.Fatal("calc-size(auto, size) -> calc-size(auto, size * 2) should be interpolable")
		}
		for _, tc := range []struct {
			p    float64
			want float64 // for auto = 200px
		}{
			{-0.25, 150},
			{0, 200},
			{0.25, 250},
			{0.5, 300},
			{0.75, 350},
			{1, 400},
			{1.25, 450},
		} {
			out := sb.Clone()
			InterpolateProperty("width", sa, sb, out, tc.p)
			if !out.Width.IsCalcSize() {
				t.Fatalf("p=%v: expected calc-size(), got %q", tc.p, out.GetPropertyValue("width"))
			}
			if got := out.Width.ResolveCalcSize(200, 0); math.Abs(got-tc.want) > 1e-6 {
				t.Errorf("p=%v (%s): ResolveCalcSize(200) = %v, want %v", tc.p, out.GetPropertyValue("width"), got, tc.want)
			}
		}
	}

	// 2. WPT calc-size-interpolation-expansion serialization cases
	for _, tc := range []struct {
		prop, a, b string
		p          float64
		want       string
		size, base float64
		wantPx     float64
	}{
		{"height", "auto", "calc-size(any, 0px)", 0.75, "calc-size(auto, 0px + (0.25 * size))", 200, 0, 50},
		{"width", "calc-size(fit-content, 20px)", "calc-size(calc-size(fit-content, 40px), size)", 0.75, "calc-size(fit-content, 35px)", 100, 0, 35},
		{"width", "calc-size(any, 20px)", "calc-size(calc-size(fit-content, 40px), size)", 0.75, "calc-size(fit-content, 35px)", 100, 0, 35},
		{"width", "calc-size(40%, size)", "calc-size(calc-size(10px, (2 * size)), size + 20px)", 0.75, "calc-size(100%, 30px + (0.1 * size))", 200, 200, 50},
		{"width", "calc-size(80px, size)", "calc-size(calc-size(10px, (2 * size)), size + 20px)", 0.75, "calc-size(any, 50px)", 200, 0, 50},
		{"width", "calc-size(min-content, 0px)", "calc-size(min-content, size)", -0.25, "", 100, 0, 0},
		{"width", "calc-size(min-content, 0px)", "calc-size(min-content, size)", 0.5, "", 100, 0, 50},
		{"width", "auto", "calc-size(any, 50px)", 0.75, "", 200, 0, 87.5},
	} {
		sa, sb := interpStyles(t, tc.prop+":"+tc.a, tc.prop+":"+tc.b)
		if !Interpolable(tc.prop, sa, sb) {
			t.Errorf("%s: %s -> %s should be interpolable", tc.prop, tc.a, tc.b)
			continue
		}
		out := sb.Clone()
		InterpolateProperty(tc.prop, sa, sb, out, tc.p)
		got := out.GetPropertyValue(tc.prop)
		if tc.want != "" && got != tc.want {
			t.Errorf("%s: %s -> %s at %v = %q, want %q", tc.prop, tc.a, tc.b, tc.p, got, tc.want)
		}
		var l Length
		if tc.prop == "height" {
			l = out.Height
		} else {
			l = out.Width
		}
		if px := l.ResolveCalcSize(tc.size, tc.base); math.Abs(px-tc.wantPx) > 1e-6 {
			t.Errorf("%s: %s -> %s at %v (%s) resolved %v, want %v", tc.prop, tc.a, tc.b, tc.p, got, px, tc.wantPx)
		}
	}

	// 3. Direct InterpolateLength guard on UnitCalc calc-size()
	{
		sa, sb := interpStyles(t, "width: calc-size(any, 20px)", "width: 60px")
		got := InterpolateLength(sa.Width, sb.Width, 0.5)
		if !got.IsCalcSize() || got.String() != "calc-size(any, 40px)" {
			t.Errorf("InterpolateLength(calc-size(any, 20px), 60px, 0.5) = %q, want calc-size(any, 40px)", got.String())
		}
	}

	// 4. Incompatible bases are discrete
	for _, tc := range []struct{ prop, a, b string }{
		{"width", "calc-size(auto, size)", "calc-size(min-content, size)"},
		{"width", "auto", "50px"}, // numeric-only default
		{"max-width", "none", "calc-size(any, 50px)"},
		{"max-width", "none", "50px"},
		{"width", "fit-content(100px)", "50px"},
	} {
		sa, sb := interpStyles(t, tc.prop+":"+tc.a, tc.prop+":"+tc.b)
		if Interpolable(tc.prop, sa, sb) {
			t.Errorf("%s: %s -> %s should not be interpolable", tc.prop, tc.a, tc.b)
		}
	}

	// 5. interpolate-size: allow-keywords enables keyword <-> length interpolation
	{
		sa, sb := interpStyles(t,
			"interpolate-size: allow-keywords; width: auto; max-width: none",
			"interpolate-size: allow-keywords; width: 50px; max-width: 50px")
		if !Interpolable("width", sa, sb) {
			t.Fatal("with interpolate-size: allow-keywords, width auto -> 50px should be interpolable")
		}
		out := sb.Clone()
		InterpolateProperty("width", sa, sb, out, 0.6)
		if px := out.Width.ResolveCalcSize(150, 0); math.Abs(px-90) > 1e-6 {
			t.Errorf("auto(150) -> 50px at 0.6 (%s) = %v, want 90", out.GetPropertyValue("width"), px)
		}
		// max-width: none never interpolates even with allow-keywords
		if Interpolable("max-width", sa, sb) {
			t.Error("max-width: none -> 50px must not interpolate even with allow-keywords")
		}
		// Different keywords never interpolate even with allow-keywords
		ka, kb := interpStyles(t,
			"interpolate-size: allow-keywords; width: auto",
			"interpolate-size: allow-keywords; width: fit-content")
		if Interpolable("width", ka, kb) {
			t.Error("width: auto -> fit-content must not interpolate even with allow-keywords")
		}
		// Transition uses the after-change (to) value of interpolate-size
		ta, tb := interpStyles(t,
			"interpolate-size: numeric-only; width: auto",
			"interpolate-size: allow-keywords; width: 50px")
		if !Interpolable("width", ta, tb) {
			t.Error("Interpolable should use after-change interpolate-size: allow-keywords")
		}
		if Interpolable("width", tb, ta) {
			t.Error("Interpolable should use after-change interpolate-size: numeric-only")
		}
	}

	// 6. Composition (add) with interpolate-size: allow-keywords and calc-size()
	{
		under, addAuto := interpStyles(t,
			"interpolate-size: allow-keywords; width: 100px",
			"interpolate-size: allow-keywords; width: auto")
		comp := under.Clone()
		CompositeProperty("width", under, addAuto, comp, CompositeAdd)
		if !comp.Width.IsCalcSize() {
			t.Fatalf("add(100px, auto) with allow-keywords = %q, want calc-size()", comp.GetPropertyValue("width"))
		}
		if px := comp.Width.ResolveCalcSize(200, 0); math.Abs(px-300) > 1e-6 {
			t.Errorf("add(100px, auto(200)) = %v, want 300", px)
		}
		// Incompatible keyword addition falls back to replace
		u2, a2 := interpStyles(t,
			"interpolate-size: allow-keywords; width: max-content",
			"interpolate-size: allow-keywords; width: auto")
		c2 := u2.Clone()
		CompositeProperty("width", u2, a2, c2, CompositeAdd)
		if got := c2.GetPropertyValue("width"); got != "auto" {
			t.Errorf("add(max-content, auto) = %q, want auto (replace)", got)
		}
	}

	// 7. Hostile deeply nested calc-size() interpolation stays bounded
	{
		v := "calc-size(auto, size)"
		for i := 0; i < 20; i++ {
			v = "calc-size(" + v + ", size + size + size)"
		}
		sa, sb := interpStyles(t, "width:"+v, "width: 50px")
		if Interpolable("width", sa, sb) {
			t.Error("over-budget calc-size() should not interpolate")
		}
		out := sb.Clone()
		InterpolateProperty("width", sa, sb, out, 0.5)
	}
}

func TestCurrentColorDepInterpolation(t *testing.T) {
	// color-mix() containing currentcolor must re-resolve against each
	// endpoint's Color during interpolation and composition.
	sa, _ := interpStyles(t, "color: rgb(255, 0, 0); border-top-color: color-mix(in srgb, currentcolor 50%, rgb(255, 255, 255))", "color: rgb(0, 0, 255)")
	// Simulate an endpoint whose Color changed (e.g. concurrent color
	// animation or keyframe clone) without re-running finalizeColors.
	sb := sa.Clone()
	sb.Color = RGB(0, 0, 255)

	out := sa.Clone()
	InterpolateProperty("border-top-color", sa, sb, out, 1.0)
	// At t=1, border-top-color should reflect sb.Color = blue:
	// color-mix(in srgb, blue 50%, white) -> R≈128, G≈128, B=255.
	got := out.BorderTopColor
	if got.R > 140 || got.B < 240 {
		t.Errorf("t=1 border-top-color = %s (R=%d G=%d B=%d), want blue-mixed (~128,128,255)", got.String(), got.R, got.G, got.B)
	}

	// Also verify currentcolor-dependent <-> bare currentcolor resolves both endpoints.
	sc, sd := interpStyles(t,
		"color: rgb(255, 0, 0); border-top-color: color-mix(in srgb, currentcolor 50%, rgb(0, 0, 0))",
		"color: rgb(0, 0, 255); border-top-color: currentcolor")
	sc.Color = RGB(0, 255, 0) // stale resolved value in sc.BorderTopColor unless re-resolved
	out2 := sc.Clone()
	InterpolateProperty("border-top-color", sc, sd, out2, 0.0)
	// At t=0: color-mix(in srgb, green 50%, black) -> R≈0, G≈128, B≈0.
	if out2.BorderTopColor.R > 15 || out2.BorderTopColor.G < 110 {
		t.Errorf("t=0 border-top-color = %s (R=%d G=%d B=%d), want green-mixed (~0,128,0)",
			out2.BorderTopColor.String(), out2.BorderTopColor.R, out2.BorderTopColor.G, out2.BorderTopColor.B)
	}
}

func TestRegisteredTypedSiblingAndSharing(t *testing.T) {
	// 1. Registered @property typed values resolve sibling-index() and sibling-count()
	sheet := `
		@property --len { syntax: "<length>"; inherits: false; initial-value: 0px; }
		@property --num { syntax: "<number>"; inherits: false; initial-value: 0; }
		@property --int { syntax: "<integer>"; inherits: false; initial-value: 0; }
		@property --ang { syntax: "<angle>"; inherits: false; initial-value: 0deg; }
		@property --tim { syntax: "<time>"; inherits: false; initial-value: 0s; }
		@property --pct { syntax: "<percentage>"; inherits: false; initial-value: 0%; }
		@property --col { syntax: "<color>"; inherits: false; initial-value: black; }
		#t {
			--len: calc(10px * sibling-index());
			--num: calc(2 * sibling-count());
			--int: sibling-index();
			--ang: calc(30deg * sibling-index());
			--tim: calc(1s * sibling-count());
			--pct: calc(10% * sibling-index());
			--col: rgb(calc(50 * sibling-index()) 0 0);
		}
	`
	root := E("div", "id=r", E("div", ""), E("div", ""), E("div", "id=t"), E("div", ""))
	cs := styleOf(t, sheet, root, "t")
	for prop, want := range map[string]string{
		"--len": "30px",
		"--num": "8",
		"--int": "3",
		"--ang": "90deg",
		"--tim": "4s",
		"--pct": "30%",
		"--col": "rgb(150, 0, 0)",
	} {
		if got := cs.GetPropertyValue(prop); got != want {
			t.Errorf("%s = %q, want %q", prop, got, want)
		}
	}

	// 2. Non-inheriting typed @property recomputing to parent's value preserves CustomProps sharing
	shareSheet := `
		@property --tw { syntax: "<length>"; inherits: false; initial-value: 0px; }
		div { --tw: 1em; font-size: 16px; }
	`
	eng := NewEngine(DefaultUAStylesheet())
	eng.SetSheets([]*Stylesheet{ParseStylesheet(shareSheet, "", OriginAuthor)})
	c := E("div", "id=c")
	p := E("div", "id=p", c)
	ps := eng.Compute(p, nil, nil, PseudoNone)
	cs2 := eng.Compute(c, nil, ps, PseudoNone)
	if got := cs2.GetPropertyValue("--tw"); got != "16px" {
		t.Fatalf("--tw = %q, want 16px", got)
	}
	if cs2.Custom != ps.Custom {
		t.Errorf("child CustomProps (%p) did not share parent CustomProps (%p) when typed @property computed equal", cs2.Custom, ps.Custom)
	}
}
