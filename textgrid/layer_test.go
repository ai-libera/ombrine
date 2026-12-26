package textgrid

import "testing"

func TestPartialOverlayScanBudget(t *testing.T) {
	x := elemCtx{layers: []Rect{{3, 2, 5, 4}, {8, 6, 12, 8}}}
	for _, r := range []Rect{{0, 0, 20, 2}, {0, 8, 20, 9}, {1, 2, 3, 4}, {12, 6, 15, 8}} {
		got, covered := x.visibleParts(nil, r, nil)
		if covered || len(got) != 1 || got[0] != r {
			t.Fatalf("outside rectangle %v became %v", r, got)
		}
	}
	if x.layerChecks != 0 {
		t.Errorf("spent %d checks outside the overlay bounds", x.layerChecks)
	}
	x.layerChecks = 0
	x.visibleParts(nil, Rect{9, 6, 11, 7}, nil)
	if x.layerChecks != len(x.layers) {
		t.Error("missed the second overlay")
	}
}
