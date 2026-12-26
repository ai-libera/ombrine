package mse

import (
	"runtime"
	"testing"
	"time"
)

// Reservations consume the same aggregate budget as retained samples;
// cancellation and detach must return them once, even before parsing.
func TestFrontierAppendReservationEdgesAndRelease(t *testing.T) {
	b := NewBudget()
	b.SetLimit(16)
	// Cleanups from earlier tests run asynchronously after collection.
	for i := 0; i < 50 && ProcessUsage() != 0; i++ {
		runtime.GC()
		time.Sleep(5 * time.Millisecond)
	}
	before := ProcessUsage()
	if before != 0 {
		t.Fatalf("outstanding process charge before reservation: %d", before)
	}
	a, c := newSB(t), newSB(t)
	a.SetBudget(b)
	c.SetBudget(b)
	defer a.Release()
	defer c.Release()
	if err := a.PrepareAppend(15); err != nil {
		t.Fatal(err)
	}
	if err := c.PrepareAppend(1); err != nil {
		t.Fatalf("exact aggregate cap: %v", err)
	}
	if err := c.PrepareAppend(1); err != ErrQuota {
		t.Fatalf("cap+1: %v", err)
	}
	if b.Used() != 16 || ProcessUsage() != before+16 {
		t.Fatalf("reservation charge: page %d, process %d", b.Used(), ProcessUsage()-before)
	}
	a.CancelAppend(15)
	a.CancelAppend(15)
	if b.Used() != 1 {
		t.Fatalf("cancel refunded sibling charge: %d", b.Used())
	}
	if err := a.PrepareAppend(15); err != nil {
		t.Fatalf("reuse after cancel: %v", err)
	}
	a.Release()
	a.Release()
	if b.Used() != 1 {
		t.Fatalf("release refunded sibling charge: %d", b.Used())
	}
	c.Release()
	if b.Used() != 0 || ProcessUsage() != before {
		t.Fatalf("release leak: page %d, process %d", b.Used(), ProcessUsage()-before)
	}
}
