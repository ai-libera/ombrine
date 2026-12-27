package dom_test

import (
	"testing"

	"browser/dom"
	"browser/html"
)

func TestNumberEditState(t *testing.T) {
	doc := html.ParseString(`<input type=number id=i value=3>`, html.ParseOptions{})
	n := doc.GetElementByID("i")
	for _, s := range []string{"-", ".", "-.", "1.", "1.e3", "1e+", " 2", "-Infinity", "1e999"} {
		n.SetEditText(s)
		if n.EditText() != s || !n.BadInput() || n.Value() != "" {
			t.Errorf("edit %q: text %q, bad %v, value %q", s, n.EditText(), n.BadInput(), n.Value())
		}
		if err := n.SetValue(s); err != nil || n.BadInput() || n.EditText() != "" || n.Value() != "" {
			t.Errorf("assignment %q: text %q, bad %v, error %v", s, n.EditText(), n.BadInput(), err)
		}
	}
	n.SetEditText("-")
	n.ResetFormControl()
	if n.EditText() != "3" || n.BadInput() {
		t.Error("reset retained edit")
	}
	n.SetEditText("-")
	n.SetAttribute("type", "text")
	if n.EditText() != "" || n.BadInput() {
		t.Error("type change retained edit")
	}
}

func TestNumberEditDisabled(t *testing.T) {
	doc := html.ParseString(`<input type=number id=i>`, html.ParseOptions{})
	n := doc.GetElementByID("i")
	n.SetEditText("1e")
	n.CommitEdit()
	n.SetAttribute("disabled", "")
	if n.HasState(dom.StateInvalid) || !n.BadInput() {
		t.Error("disabled field should retain the edit without blocking validation")
	}
	n.RemoveAttribute("disabled")
	if !n.HasState(dom.StateInvalid) {
		t.Error("re-enabled field should be invalid")
	}
}
