package css

import "testing"

func TestUnknownMediaSerialization(t *testing.T) {
	for _, q := range []string{"(width > calc(0px * sibling-index()))", "(width > calc(0px * sibling-count()))"} {
		if got := ParseMediaQueryList(q).String(); got != q {
			t.Errorf("%s serialized as %s", q, got)
		}
	}
}
