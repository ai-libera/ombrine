package webapi

import (
	"strings"
	"testing"
)

func TestDiscardHistoryBounds(t *testing.T) {
	cycle := &sval{kind: svObject, keys: []string{"self"}}
	cycle.vals = []*sval{cycle}
	for _, bad := range []*sval{
		cycle, {kind: svHost}, {kind: svString, s: strings.Repeat("x", 16385)},
		{kind: svArray, length: 1 << 30}, {kind: svObject, keys: make([]string, 257), vals: make([]*sval, 257)},
	} {
		w := &Window{historyState: bad}
		if w.DiscardHistory() != nil {
			t.Errorf("retained kind %d", bad.kind)
		}
	}
	child := &sval{kind: svString, s: "test"}
	w := &Window{historyState: &sval{kind: svObject, keys: []string{"key"}, vals: []*sval{child}}}
	saved, ok := w.DiscardHistory().(*sval)
	child.s = "changed"
	if !ok || saved.vals[0].s != "test" {
		t.Error("did not detach history data")
	}
}
