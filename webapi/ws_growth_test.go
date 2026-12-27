package webapi

import (
	"browser/netload"
	"bytes"
	"testing"
)

func TestWSGrowthInflation(t *testing.T) {
	cfg := netload.WebSocketDeflate{Enabled: true, ServerMaxWindowBits: 15, ClientMaxWindowBits: 15}
	for _, n := range []int{1 << 20, 2 << 20, 4 << 20} {
		d := newWSDeflater(cfg)
		src, err := d.compress(bytes.Repeat([]byte("x"), n))
		if err != nil {
			t.Fatal(err)
		}
		inf := newWSInflater(cfg)
		var total, held int64
		out, _, err := inf.inflate(src, func(k int64) bool {
			if k > 0 {
				total += k
			}
			held += k
			return true
		})
		if err != nil {
			t.Fatal(err)
		}
		if total > 4*int64(n) || held != int64(cap(out)) {
			t.Fatalf("allocation cost %d retained %d", total, held)
		}
		t.Logf("output=%d wire=%d cumulative admitted allocations=%d retained=%d", len(out), len(src), total, held)
	}
}

func TestWSGrowthAssembly(t *testing.T) {
	for _, n := range []int{1 << 20, 2 << 20, 4 << 20} {
		var buf []byte
		var total, held, copied int64
		for size := 1; size <= n; size++ {
			var ok bool
			if size > cap(buf) {
				copied += int64(len(buf))
			}
			buf, ok = wsGrowReceive(buf, size, wsMaxMessage, func(k int64) bool {
				if k > 0 {
					total += k
				}
				held += k
				return true
			})
			if !ok {
				t.Fatal("growth refused")
			}
		}
		if copied > 2*int64(n) || total > 4*int64(n) || held != int64(cap(buf)) {
			t.Fatalf("cost %d held %d", total, held)
		}
	}
}
func TestWSProcessAdmission(t *testing.T) {
	old := netProcLimit.Load()
	base := netProcUsed.Load()
	netProcLimit.Store(base + 1)
	defer netProcLimit.Store(old)
	for attempt := 0; attempt < 100; attempt++ {
		start := make(chan struct{})
		results := make(chan bool, 2)
		a, b := newNetBudget(), newNetBudget()
		for _, page := range []*netBudget{a, b} {
			go func(p *netBudget) { <-start; results <- p.tryCharge(1) }(page)
		}
		close(start)
		x, y := <-results, <-results
		if x == y {
			t.Fatal("expected exactly one admission")
		}
		for _, p := range []*netBudget{a, b} {
			if p.held > 0 {
				p.uncharge(1)
			}
		}
	}
}
