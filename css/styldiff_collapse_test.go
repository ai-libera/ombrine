package css

import "testing"

// Visibility transitions involving VisibilityCollapse affect table/flex
// layout and must report StyleLayout; visible <-> hidden stays paint-only.
func TestDiffStylesVisibilityCollapse(t *testing.T) {
	mk := func(v Visibility) *ComputedStyle {
		cs := InitialStyle().Clone()
		cs.Visibility = v
		return cs
	}
	vis := mk(VisibilityVisible)
	hid := mk(VisibilityHidden)
	col := mk(VisibilityCollapse)

	check := func(name string, a, b *ComputedStyle, want StyleChange) {
		t.Helper()
		if got := DiffStyles(a, b); got != want {
			t.Errorf("%s: DiffStyles = %b, want %b", name, got, want)
		}
		if got := diffStylesReflect(a, b); got != want {
			t.Errorf("%s: diffStylesReflect = %b, want %b", name, got, want)
		}
	}

	check("visible->visible", vis, vis.Clone(), 0)
	check("collapse->collapse", col, col.Clone(), 0)
	check("visible->hidden", vis, hid, StylePaint|StyleInherited)
	check("hidden->visible", hid, vis, StylePaint|StyleInherited)
	check("visible->collapse", vis, col, StyleLayout|StyleInherited)
	check("collapse->visible", col, vis, StyleLayout|StyleInherited)
	check("hidden->collapse", hid, col, StyleLayout|StyleInherited)
	check("collapse->hidden", col, hid, StyleLayout|StyleInherited)
}
