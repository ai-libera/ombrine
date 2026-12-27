package js

import (
	"sync"
	"testing"
)

// EXEC-03: AdjustExternalMemory accounts host-owned memory (e.g. Wasm
// linear memory) in MemoryUsage, MeasureMemory and the per-runtime limit.
func TestExternalMemoryAccounting(t *testing.T) {
	rt := New()
	rt.SetMemoryLimit(8 << 20)

	if err := rt.AdjustExternalMemory(4 << 20); err != nil {
		t.Fatalf("AdjustExternalMemory(4 MiB) failed: %v", err)
	}
	if got := rt.ExternalMemory(); got != 4<<20 {
		t.Fatalf("ExternalMemory() = %d, want %d", got, 4<<20)
	}
	if got := rt.MeasureMemory(); got < 4<<20 {
		t.Fatalf("MeasureMemory() = %d, want >= 4 MiB", got)
	}

	// External memory alone past limit is refused and rolled back.
	if err := rt.AdjustExternalMemory(6 << 20); !IsInterrupted(err) {
		t.Fatalf("AdjustExternalMemory past limit = %v, want InterruptedError", err)
	}
	if got := rt.ExternalMemory(); got != 4<<20 {
		t.Fatalf("ExternalMemory() after rejected add = %d, want 4 MiB", got)
	}

	// Combined JS + external memory past the 8 MiB limit terminates script.
	if err := rt.AdjustExternalMemory(3 << 20); err != nil { // total external: 7 MiB
		t.Fatalf("AdjustExternalMemory(3 MiB) failed: %v", err)
	}
	_, err := rt.RunScript("oom.js", `
		var a = [];
		for (var i = 0; i < 64; i++) a.push(new Uint8Array(256 * 1024));
	`)
	if !IsInterrupted(err) {
		t.Fatalf("expected JS + external memory to hit 8 MiB limit, got err=%v", err)
	}

	// Negative delta releases and clamps at 0.
	rt.ClearInterrupt()
	if err := rt.AdjustExternalMemory(-(100 << 20)); err != nil {
		t.Fatalf("negative AdjustExternalMemory failed: %v", err)
	}
	if got := rt.ExternalMemory(); got != 0 {
		t.Fatalf("ExternalMemory() after release = %d, want 0", got)
	}

	// Concurrent adjustments stay consistent under -race.
	rt.SetMemoryLimit(1 << 30)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				_ = rt.AdjustExternalMemory(1024)
				_ = rt.AdjustExternalMemory(-1024)
			}
		}()
	}
	wg.Wait()
	if got := rt.ExternalMemory(); got != 0 {
		t.Fatalf("ExternalMemory() after balanced concurrent ops = %d, want 0", got)
	}
}

// EXEC-03 / js/TODO.md: Interrupted() and InterruptError() report pending
// interrupts directly without entering JS.
func TestRuntimeInterruptedAccessor(t *testing.T) {
	rt := New()
	if rt.Interrupted() {
		t.Fatal("fresh runtime reported Interrupted() == true")
	}
	if err := rt.InterruptError(); err != nil {
		t.Fatalf("fresh runtime InterruptError() = %v, want nil", err)
	}
	rt.Interrupt("stop-test")
	if !rt.Interrupted() {
		t.Fatal("expected Interrupted() == true after Interrupt")
	}
	err := rt.InterruptError()
	if !IsInterrupted(err) {
		t.Fatalf("InterruptError() = %v, want InterruptedError", err)
	}
	rt.ClearInterrupt()
	if rt.Interrupted() || rt.InterruptError() != nil {
		t.Fatal("expected interrupt cleared after ClearInterrupt")
	}
}
