package js

import (
	"strings"
	"testing"
	"time"
)

// TestOrderedMapIterPruneLinear verifies that non-LIFO iterator closure and
// pruneIters stay amortized O(1) instead of rescanning all K iterators on
// every newIter call.
func TestOrderedMapIterPruneLinear(t *testing.T) {
	// Structural check: when pruneIters runs at cap with mostly live iterators,
	// it must leave proportional slack so the next O(K) newIter calls do not
	// immediately trigger another full scan.
	{
		m := newOrderedMap()
		live := make([]*mapIterState, 0, 1024)
		for len(m.iters) < 1024 || len(m.iters) < cap(m.iters) {
			live = append(live, m.newIter())
		}
		// Simulate an abandoned (unclosed, GC'd) slot by detaching one old
		// iterator without calling close(), leaving len == cap.
		live[0].m = nil
		m.pruneIters()
		slack := cap(m.iters) - len(m.iters)
		if slack < len(m.iters)/4 {
			t.Errorf("pruneIters left insufficient slack: len=%d cap=%d slack=%d (causes O(N*K) rescans)",
				len(m.iters), cap(m.iters), slack)
		}
		_ = live[len(live)-1]
	}

	// FIFO close + newIter rotation scaling check.
	run := func(k, rounds int) time.Duration {
		m := newOrderedMap()
		q := make([]*mapIterState, 0, k)
		for i := 0; i < k; i++ {
			q = append(q, m.newIter())
		}
		for len(m.iters) < cap(m.iters) {
			q = append(q, m.newIter())
		}
		start := time.Now()
		head := 0
		for i := 0; i < rounds; i++ {
			q[head].close()
			q[head] = m.newIter()
			head++
			if head == len(q) {
				head = 0
			}
		}
		for _, it := range q {
			it.close()
		}
		return time.Since(start)
	}

	dSmall := run(2048, 2000)
	dLarge := run(16384, 2000)
	ratio := float64(dLarge) / float64(max(dSmall, time.Nanosecond))
	t.Logf("FIFO iter rotation (2000 rounds): K~2K=%v, K~16K=%v, ratio=%.2fx", dSmall, dLarge, ratio)
	if ratio > 4.0 && dLarge > 20*time.Millisecond {
		t.Fatalf("quadratic scaling in orderedMap.newIter/pruneIters: K~16K took %v (%.2fx of K~2K=%v)",
			dLarge, ratio, dSmall)
	}
}

// TestOrderedMapCompactWithManyItersLinear verifies that deleting and
// re-inserting entries on a Map with many live iterators does not trigger
// O(N*K) compactions, and that deferred compaction still preserves exact
// iteration order for all live iterators once it runs.
func TestOrderedMapCompactWithManyItersLinear(t *testing.T) {
	run := func(k, rounds int) time.Duration {
		m := newOrderedMap()
		for i := 0; i < 16; i++ {
			m.set(Int(i), Int(i))
		}
		iters := make([]*mapIterState, k)
		for i := 0; i < k; i++ {
			iters[i] = m.newIter()
		}
		start := time.Now()
		for r := 0; r < rounds; r++ {
			for i := 0; i < 8; i++ {
				m.delete(Int(i))
			}
			for i := 0; i < 8; i++ {
				m.set(Int(i), Int(r))
			}
		}
		_ = iters[0]
		return time.Since(start)
	}

	// Structural check: with K=1000 live iterators on a 16-entry map, deleting
	// 8 entries must defer compaction rather than running O(K) compact every 8
	// deletes.
	{
		m := newOrderedMap()
		for i := 0; i < 16; i++ {
			m.set(Int(i), Int(i))
		}
		iters := make([]*mapIterState, 1000)
		for i := range iters {
			iters[i] = m.newIter()
		}
		for i := 0; i < 8; i++ {
			m.delete(Int(i))
		}
		if len(m.entries) != 16 {
			t.Errorf("compacted eagerly with 1000 live iterators after only 8 deletes: len(entries)=%d", len(m.entries))
		}
		_ = iters[0]
	}

	dSmall := run(1000, 1000)
	dLarge := run(16000, 1000)
	ratio := float64(dLarge) / float64(max(dSmall, time.Nanosecond))
	t.Logf("compact oscillation (1000 rounds x 8 del/set): K=1K=%v, K=16K=%v, ratio=%.2fx", dSmall, dLarge, ratio)
	if ratio > 4.0 && dLarge > 20*time.Millisecond {
		t.Fatalf("quadratic scaling in orderedMap.compact with many live iterators: K=16K took %v (%.2fx of K=1K=%v)",
			dLarge, ratio, dSmall)
	}

	// Correctness: verify that crossing the deferred compaction threshold
	// with multiple live iterators at different positions yields exact entries.
	m := newOrderedMap()
	for i := 0; i < 20; i++ {
		m.set(Int(i), Int(i*10))
	}
	it0 := m.newIter()
	it1 := m.newIter()
	it2 := m.newIter()
	// Advance it1 by 5, it2 by 15.
	for i := 0; i < 5; i++ {
		if k, _, ok := it1.step(); !ok || k.num != float64(i) {
			t.Fatalf("it1 step %d: got (%v, %v)", i, k, ok)
		}
	}
	for i := 0; i < 15; i++ {
		if k, _, ok := it2.step(); !ok || k.num != float64(i) {
			t.Fatalf("it2 step %d: got (%v, %v)", i, k, ok)
		}
	}
	// Churn enough deletes/sets to force compaction with 3 live iterators.
	for r := 0; r < 20; r++ {
		for i := 0; i < 10; i++ {
			m.delete(Int(i))
		}
		for i := 0; i < 10; i++ {
			m.set(Int(i), Int(r))
		}
	}
	// Remaining order must be 10..19, then 0..9.
	var got0, got1, got2 []int
	for k, _, ok := it0.step(); ok; k, _, ok = it0.step() {
		got0 = append(got0, int(k.num))
	}
	for k, _, ok := it1.step(); ok; k, _, ok = it1.step() {
		got1 = append(got1, int(k.num))
	}
	for k, _, ok := it2.step(); ok; k, _, ok = it2.step() {
		got2 = append(got2, int(k.num))
	}
	wantFull := []int{10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9}
	wantIt2 := []int{15, 16, 17, 18, 19, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9}
	eq := func(a, b []int) bool {
		if len(a) != len(b) {
			return false
		}
		for i := range a {
			if a[i] != b[i] {
				return false
			}
		}
		return true
	}
	if !eq(got0, wantFull) {
		t.Fatalf("it0 got %v, want %v", got0, wantFull)
	}
	if !eq(got1, wantFull) {
		t.Fatalf("it1 got %v, want %v", got1, wantFull)
	}
	if !eq(got2, wantIt2) {
		t.Fatalf("it2 got %v, want %v", got2, wantIt2)
	}
}

// TestOrderedMapClearWithManyItersLinear verifies that Map.prototype.clear is
// O(1) with respect to the number of live iterators and preserves ES262 clear
// semantics for active iterators.
func TestOrderedMapClearWithManyItersLinear(t *testing.T) {
	run := func(k, rounds int) time.Duration {
		m := newOrderedMap()
		iters := make([]*mapIterState, k)
		for i := 0; i < k; i++ {
			iters[i] = m.newIter()
		}
		start := time.Now()
		for r := 0; r < rounds; r++ {
			m.set(Int(1), Int(r))
			m.clear()
		}
		_ = iters[0]
		return time.Since(start)
	}

	dSmall := run(1000, 500)
	dLarge := run(16000, 500)
	ratio := float64(dLarge) / float64(max(dSmall, time.Nanosecond))
	t.Logf("clear with many iters (500 rounds): K=1K=%v, K=16K=%v, ratio=%.2fx", dSmall, dLarge, ratio)
	if ratio > 4.0 && dLarge > 20*time.Millisecond {
		t.Fatalf("quadratic scaling in orderedMap.clear with many live iterators: K=16K took %v (%.2fx of K=1K=%v)",
			dLarge, ratio, dSmall)
	}

	// Semantics: an active iterator whose map is cleared and repopulated (even
	// followed by deletes and compaction) must yield the new entries from 0.
	rt := New()
	v, err := rt.RunScript("clear_iter.js", `
		const m = new Map([[1, "a"], [2, "b"]]);
		const it1 = m.keys();
		const it2 = m.keys();
		if (it1.next().value !== 1) throw new Error("pre1");
		m.clear();
		for (let i = 10; i < 30; i++) m.set(i, i);
		for (let i = 10; i < 25; i++) m.delete(i);
		const out1 = [...it1];
		const out2 = [...it2];
		out1.join(",") + "|" + out2.join(",");
	`)
	if err != nil {
		t.Fatalf("script error: %v", err)
	}
	want := "25,26,27,28,29|25,26,27,28,29"
	if got := v.StringValue(); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// TestOrderedMapMemoryAccountingLimits verifies that Map and Set growth via
// both fast-call paths (fastMapSet/fastSetAdd) and collection helpers (copyMap)
// is accurately charged against Runtime.SetMemoryLimit.
func TestOrderedMapMemoryAccountingLimits(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "map_4094_fast",
			src: `
				const maps = [];
				for (let i = 0; i < 1000; i++) {
					const m = new Map();
					for (let j = 0; j < 4094; j++) m.set(j, j);
					maps.push(m);
				}
			`,
		},
		{
			name: "set_4094_fast",
			src: `
				const sets = [];
				for (let i = 0; i < 1000; i++) {
					const s = new Set();
					for (let j = 0; j < 4094; j++) s.add(j);
					sets.push(s);
				}
			`,
		},
		{
			name: "map_200_many",
			src: `
				const maps = [];
				for (let i = 0; i < 10000; i++) {
					const m = new Map();
					for (let j = 0; j < 200; j++) m.set(j, j);
					maps.push(m);
				}
			`,
		},
		{
			name: "set_union_copyMap_4094",
			src: `
				const base = new Set();
				for (let j = 0; j < 4094; j++) base.add(j);
				const empty = new Set();
				const copies = [];
				for (let i = 0; i < 1000; i++) {
					copies.push(base.union(empty));
				}
			`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rt := New()
			rt.SetMemoryLimit(16 << 20)
			_, err := rt.RunScript(tc.name+".js", tc.src)
			if err == nil {
				t.Fatalf("%s: expected OOM interruption under 16 MiB limit, got nil", tc.name)
			}
			if !strings.Contains(err.Error(), "memory") && !strings.Contains(err.Error(), "interrupted") {
				t.Fatalf("%s: unexpected error: %v", tc.name, err)
			}
		})
	}
}
