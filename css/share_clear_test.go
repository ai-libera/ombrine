package css

import "testing"

func TestClearShareTables(t *testing.T) {
	sheet := ParseStylesheet(`
		body { color: rgb(10, 20, 30); }
		.card { color: rgb(40, 50, 60); width: 120px; box-shadow: 0 2px 4px red; }
	`, "", OriginAuthor)
	e := NewEngine(DefaultUAStylesheet())
	e.SetSheets([]*Stylesheet{sheet})

	c1 := E("div", "class=card")
	c2 := E("div", "class=card")
	body := E("body", "", c1, c2)
	root := E("html", "", body)

	hcs := e.Compute(root, nil, nil, PseudoNone)
	bcs := e.Compute(body, nil, hcs, PseudoNone)
	s1 := e.Compute(c1, nil, bcs, PseudoNone)
	s2 := e.Compute(c2, nil, bcs, PseudoNone)

	if s1.RareResetStyle != s2.RareResetStyle || s1.BoxResetStyle != s2.BoxResetStyle || s1.InheritedStyle != s2.InheritedStyle {
		t.Fatalf("expected groups to be shared before ClearShareTables")
	}
	if len(e.inhShare) == 0 || len(e.resShare) == 0 || len(e.rareShare) == 0 {
		t.Fatalf("expected non-empty share tables before ClearShareTables (inh=%d res=%d rare=%d)",
			len(e.inhShare), len(e.resShare), len(e.rareShare))
	}

	e.ClearShareTables()
	if len(e.inhShare) != 0 || len(e.resShare) != 0 || len(e.rareShare) != 0 {
		t.Fatalf("share tables not cleared: inh=%d res=%d rare=%d",
			len(e.inhShare), len(e.resShare), len(e.rareShare))
	}

	// Recomputing after ClearShareTables repopulates and shares fresh groups
	// without keeping the old generation's group pointers.
	s3 := e.Compute(c1, nil, bcs, PseudoNone)
	s4 := e.Compute(c2, nil, bcs, PseudoNone)
	if s3.RareResetStyle == s1.RareResetStyle {
		t.Errorf("recomputed rare group unexpectedly reused pre-clear pointer")
	}
	if s3.RareResetStyle != s4.RareResetStyle || s3.BoxResetStyle != s4.BoxResetStyle || s3.InheritedStyle != s4.InheritedStyle {
		t.Errorf("groups not shared after ClearShareTables")
	}
}
