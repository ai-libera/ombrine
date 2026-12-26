package js

import (
	"sync"
	"testing"
)

func TestRuntimeInterruptedAccessors(t *testing.T) {
	var nilRT *Runtime
	if nilRT.Interrupted() || nilRT.InterruptError() != nil {
		t.Fatal("nil Runtime reported interrupted")
	}

	rt := New()
	if rt.Interrupted() || rt.InterruptError() != nil {
		t.Fatal("fresh Runtime reported interrupted")
	}

	// A pending watcher memory-check request is not a termination and must
	// not cause Interrupted/InterruptError to report true or trigger a walk.
	rt.interruptFlag.Store(flagMemCheck)
	if rt.Interrupted() || rt.InterruptError() != nil {
		t.Fatal("flagMemCheck reported as interrupted")
	}
	rt.interruptFlag.Store(0)

	rt.Interrupt("stop-now")
	if !rt.Interrupted() {
		t.Fatal("Interrupted() = false after Interrupt")
	}
	err := rt.InterruptError()
	if !IsInterrupted(err) {
		t.Fatalf("InterruptError() = %v, want *InterruptedError", err)
	}
	if ie, ok := err.(*InterruptedError); !ok || ie.Reason != "stop-now" {
		t.Fatalf("InterruptError() = %#v, want Reason=stop-now", err)
	}

	// Default reason when nil is passed to Interrupt.
	rt.Interrupt(nil)
	if ie, ok := rt.InterruptError().(*InterruptedError); !ok || ie.Reason != "interrupted" {
		t.Fatalf("nil reason InterruptError() = %#v, want Reason=interrupted", ie)
	}

	rt.ClearInterrupt()
	if rt.Interrupted() || rt.InterruptError() != nil {
		t.Fatal("still interrupted after ClearInterrupt")
	}

	// Concurrent Interrupt/ClearInterrupt/Interrupted/InterruptError must be race-free.
	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(2)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				rt.Interrupt("r")
				rt.ClearInterrupt()
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 2000; i++ {
			_ = rt.Interrupted()
			_ = rt.InterruptError()
		}
		close(stop)
	}()
	wg.Wait()
	rt.ClearInterrupt()
}
