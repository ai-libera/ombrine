package style

import (
	"testing"

	"browser/html"
)

func TestInvalidateStylesDropsOldGroupPointers(t *testing.T) {
	doc := html.ParseString(`<!DOCTYPE html><style>
		.card { color: rgb(40, 50, 60); width: 120px; box-shadow: 0 2px 4px red; }
	</style><body><div class=card id=a>a</div><div class=card id=b>b</div></body>`, html.ParseOptions{})
	r := NewResolver(doc)
	s1 := r.Style(doc.GetElementByID("a"))
	r.InvalidateStyles()
	s2 := r.Style(doc.GetElementByID("b"))
	if s2.RareResetStyle == s1.RareResetStyle {
		t.Errorf("after InvalidateStyles, recomputed style still pinned pre-invalidation RareResetStyle pointer")
	}
	if s2.BoxResetStyle == s1.BoxResetStyle {
		t.Errorf("after InvalidateStyles, recomputed style still pinned pre-invalidation BoxResetStyle pointer")
	}
}
