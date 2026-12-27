package layout

import (
	"testing"

	"browser/html"
)

func TestNumberEditLabel(t *testing.T) {
	doc := html.ParseString(`<input id=i type=number placeholder=amount>`, html.ParseOptions{})
	n := doc.GetElementByID("i")
	for _, text := range []string{"-", "-.", "-.5", "1e", "4-2"} {
		n.SetEditText(text)
		if got, placeholder := controlLabel(n, replTextInput); got != text || placeholder {
			t.Errorf("%q displayed as %q, placeholder %v", text, got, placeholder)
		}
	}
	n.CommitEdit()
	if got, placeholder := controlLabel(n, replTextInput); got != "4-2" || placeholder {
		t.Errorf("after commit got %q, placeholder %v", got, placeholder)
	}
	n.SetEditText("")
	if got, placeholder := controlLabel(n, replTextInput); got != "amount" || !placeholder {
		t.Errorf("after clearing got %q, placeholder %v", got, placeholder)
	}
}
