package css

import "testing"

func TestUserStyleQueryConflict(t *testing.T) {
	e := NewEngine(DefaultUAStylesheet())
	var theme, other NameBloom
	theme.Add("--theme")
	other.Add("--scroll-y")

	// No user sheets: never conflicts.
	if e.UserStyleQueryConflict(&theme) {
		t.Fatal("empty user sheets unexpectedly conflicted")
	}

	// User sheet with @container style(--theme: dark).
	u1 := ParseStylesheet(`@container style(--theme: dark) { .card { color: white; } }`, "", OriginUser)
	e.SetUserSheets([]*Stylesheet{u1})
	if !e.UserStyleQueryConflict(&theme) {
		t.Error("expected conflict for --theme while engine dirty")
	}
	if e.UserStyleQueryConflict(&other) {
		t.Error("unexpected conflict for unrelated --scroll-y")
	}

	// Ensure index populates rulesGen and caches userStyleBloom.
	_ = e.IndexGeneration()
	if !e.UserStyleQueryConflict(&theme) {
		t.Error("expected conflict for --theme after IndexGeneration")
	}
	if e.userStyleGen != e.rulesGen+1 {
		t.Errorf("userStyleGen = %d, want %d", e.userStyleGen, e.rulesGen+1)
	}

	// Replacing user sheets invalidates cached bloom.
	u2 := ParseStylesheet(`.card { color: red; }`, "", OriginUser)
	e.SetUserSheets([]*Stylesheet{u2})
	_ = e.IndexGeneration()
	if e.UserStyleQueryConflict(&theme) {
		t.Error("stale cached conflict remained after SetUserSheets replaced user sheet")
	}

	// Cyclic @import must terminate without infinite recursion.
	cyc := &Stylesheet{}
	cyc.Rules = []Rule{&ImportRule{Sheet: cyc}}
	e.SetUserSheets([]*Stylesheet{cyc})
	if e.UserStyleQueryConflict(&other) {
		t.Error("cyclic empty @import sheet unexpectedly conflicted")
	}

	// Excessive nesting depth saturates conservatively to conflict.
	inner := Rule(&StyleRule{})
	for i := 0; i < maxUserStyleScanDepth+2; i++ {
		inner = &MediaRule{Rules: []Rule{inner}}
	}
	e.SetUserSheets([]*Stylesheet{{Rules: []Rule{inner}}})
	if !e.UserStyleQueryConflict(&other) {
		t.Error("excessive nesting depth should conservatively conflict")
	}
}
