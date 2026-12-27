package js

import (
	"strings"
	"testing"
)

func TestPrependSharesSuffix(t *testing.T) {
	base := concatStrings(newFlatString(strings.Repeat("a", 64)), newFlatString("b"))
	s := base
	for range 64 {
		s = concatStrings(newFlatString("x"), s)
	}
	if s.right != base || s.left == nil || s.left.nb != 64 {
		t.Fatal("expected a short head sharing the original suffix")
	}
	branch := concatStrings(base, newFlatString("!"))
	s = concatStrings(newFlatString("y"), s)
	tail := strings.Repeat("a", 64) + "b"
	if base.flat() != tail || branch.flat() != tail+"!" || s.flat() != "y"+strings.Repeat("x", 64)+tail {
		t.Fatal("shared suffix changed")
	}
}
