package netcost

import (
	"testing"

	"browser/internal/androidenv"
)

func TestAndroidMetered(t *testing.T) {
	var n androidenv.Network
	current := func() androidenv.Network { return n }
	for _, want := range []bool{true, false, true} {
		n.Metered = want
		if got := metered(t.Context(), true, current); got != want {
			t.Fatalf("shell reported metered=%v, got %v", want, got)
		}
	}
}
