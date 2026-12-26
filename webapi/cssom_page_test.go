package webapi_test

import (
	"strings"
	"testing"
)

// Mutating CSSPageRule.style must preserve the rule's @page margin boxes.
func TestCSSOMPageRuleStyleMutationPreservesMargins(t *testing.T) {
	e := newEnv(t, `<style id=st>@page :first { margin: 1in; @top-left { content: "Header"; color: red; } @bottom-center { content: counter(page); } }</style>`)
	txt := e.String(`var r = document.getElementById('st').sheet.cssRules[0]; r.style.margin = '2in'; r.cssText`)
	if !strings.Contains(txt, "margin: 2in;") {
		t.Errorf("cssText = %q, want updated margin: 2in;", txt)
	}
	if !strings.Contains(txt, "@top-left") || !strings.Contains(txt, `"Header"`) {
		t.Errorf("cssText = %q, want @top-left margin box preserved after style mutation", txt)
	}
	if !strings.Contains(txt, "@bottom-center") {
		t.Errorf("cssText = %q, want @bottom-center margin box preserved after style mutation", txt)
	}

	// Clearing all declarations on CSSPageRule.style must still keep margin boxes.
	txt2 := e.String(`var r = document.getElementById('st').sheet.cssRules[0]; r.style.cssText = ''; r.cssText`)
	if !strings.Contains(txt2, "@top-left") || !strings.Contains(txt2, "@bottom-center") {
		t.Errorf("after clearing style.cssText, cssText = %q, want margin boxes preserved", txt2)
	}
}
