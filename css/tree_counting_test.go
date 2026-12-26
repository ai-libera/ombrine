package css

import (
	"strings"
	"testing"
)

func TestTextUsesTreeCountingEscapes(t *testing.T) {
	cases := []struct {
		name      string
		text      string
		wantIndex bool
		wantCount bool
	}{
		{"plain_index", "margin-left: calc(sibling-index() * 10px)", true, false},
		{"plain_count", "padding-left: calc(sibling-count() * 5px)", false, true},
		{"escaped_index", `margin-left: calc(\73 ibling-index() * 10px)`, true, false},
		{"escaped_count", `padding-left: calc(sibling\2d count() * 5px)`, false, true},
		{"escaped_both", `a: \73 ibling-index(); b: sibling\2d count()`, true, true},
		{"backslash_without_tree_counting", `content: "\2022 "; width: calc(100% - 10px)`, false, false},
		{"oversized_with_backslash_and_paren", `content: "\2022 "; width: calc(10px); ` + strings.Repeat("a", 1<<16), true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotI, gotC := TextUsesTreeCounting(tc.text)
			if gotI != tc.wantIndex || gotC != tc.wantCount {
				t.Errorf("TextUsesTreeCounting(%q) = (%v, %v), want (%v, %v)",
					tc.name, gotI, gotC, tc.wantIndex, tc.wantCount)
			}
		})
	}
}
