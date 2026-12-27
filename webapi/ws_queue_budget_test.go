package webapi

import (
	"testing"
)

func TestWSTinySendBudget(t *testing.T) {
	for _, size := range []int{0, 1} {
		nb := newNetBudget()
		nb.limit = 1024
		c := newWSConn(nb, func() {})
		accepted := 0
		for accepted < 100000 && c.enqueue(wsFrame{op: 1, payload: make([]byte, size)}) {
			accepted++
		}
		t.Logf("size=%d accepted=%d queued=%d held=%d", size, accepted, c.queued, nb.held)
		if accepted == 0 || accepted > 32 || nb.held < int64(accepted*32+c.queued) || nb.held > nb.limit {
			t.Errorf("missing frame charge")
		}
		c.abort()
		c.abort()
		if nb.held != 0 {
			t.Errorf("held after abort: %d", nb.held)
		}
	}
}
