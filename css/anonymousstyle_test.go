package css

import "testing"

// AnonymousStyle shares the parent's inherited group and the initial
// reset/rare groups until a setter writes one; parents and anonymous
// boxes must copy before they diverge.
func TestAnonymousStyleSharesGroups(t *testing.T) {
	eng := NewEngine(DefaultUAStylesheet())
	eng.SetSheets([]*Stylesheet{ParseStylesheet(`body { color: rgb(1, 2, 3); width: 40px }`, "", OriginAuthor)})
	body := E("body", "")
	root := E("html", "", body)
	body.parent = root
	root.kids = append(root.kids, body)
	rcs := eng.Compute(root, nil, nil, PseudoNone)
	bcs := eng.Compute(body, nil, rcs, PseudoNone)

	a := AnonymousStyle(bcs, DisplayBlock)
	if a.Display != DisplayBlock || a.Color != bcs.Color || a.Width != LengthAuto {
		t.Fatalf("anonymous style: display %v color %v width %v", a.Display, a.Color, a.Width)
	}
	if a.InheritedStyle != bcs.InheritedStyle || !a.inhShared || !bcs.inhShared {
		t.Error("anonymous style does not share the parent's inherited group shared")
	}
	ini := initialGroups
	if a.BoxResetStyle != &ini.box || a.SpacingResetStyle != &ini.spacing || a.resShared != resAll {
		t.Error("anonymous style does not share the initial reset groups")
	}
	// A write through the copy-on-write setters must not touch the
	// parent or the initial style, and the other style must keep its
	// values.
	oldColor := bcs.Color
	other := InitialStyle()
	other.Color = Color{R: 9, B: 9, A: 255}
	CopyProperty("color", other, bcs)
	if bcs.Color == oldColor || a.Color != oldColor {
		t.Errorf("inherited copy-on-write: parent %v anonymous %v", bcs.Color, a.Color)
	}
	if a.InheritedStyle == bcs.InheritedStyle {
		t.Error("parent and anonymous style still share the group after a parent write")
	}
	CopyProperty("width", bcs, a)
	if a.Width != Px(40) || a.BoxResetStyle == &ini.box || ini.box.Width != LengthAuto {
		t.Errorf("reset copy-on-write: width %v shared %v initial %v", a.Width, a.BoxResetStyle == &ini.box, ini.box.Width)
	}
	checkInitialGroups(t)
	_ = rcs
}
