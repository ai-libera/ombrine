package layout

import (
	"testing"

	"browser/css"
)

func TestCapitalizeEnclosedSymbols(t *testing.T) {
	if got := transformText("ⓐⓑⓒ hello", css.TextTransformCapitalize); got != "ⓐⓑⓒ Hello" {
		t.Errorf("got %q", got)
	}
}
