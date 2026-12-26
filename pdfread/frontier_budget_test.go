package pdfread

import (
	"errors"
	"math"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Keep all cumulative work meters at the same inclusive boundary. A
// rejected charge must never wrap the meter and reopen the allowance.
func TestFrontierBudgetChargeBoundaries(t *testing.T) {
	for _, name := range []string{"ops", "decoded", "pixels", "paint", "geometry"} {
		t.Run(name, func(t *testing.T) {
			b := &Budget{MaxOps: 8, MaxDecoded: 8, MaxPixels: 8, MaxPaint: 8, MaxGeometry: 8}
			charges := map[string]func(int64) error{"ops": b.ChargeOps, "decoded": b.ChargeDecoded, "pixels": b.ChargePixels, "paint": b.ChargePaint, "geometry": b.ChargeGeometry}
			charge := charges[name]
			if err := charge(7); err != nil {
				t.Fatal(err)
			}
			if err := charge(-1); !errors.Is(err, ErrBudget) {
				t.Fatalf("negative charge: %v", err)
			}
			if err := charge(1); err != nil {
				t.Fatalf("exact cap: %v", err)
			}
			if err := charge(1); !errors.Is(err, ErrBudget) {
				t.Fatalf("cap+1: %v", err)
			}
			for _, n := range []int64{math.MaxInt64, math.MaxInt64, 1, 0} {
				if err := charge(n); !errors.Is(err, ErrBudget) {
					t.Fatalf("exhausted charge %d: %v", n, err)
				}
			}
			if name == "decoded" && b.RemainingDecoded() != 0 {
				t.Fatal("exhausted decoded budget reopened")
			}
		})
	}
	b := &Budget{MaxFonts: 1}
	if err := b.ChargeFont(); err != nil {
		t.Fatal(err)
	}
	if err := b.ChargeFont(); !errors.Is(err, ErrBudget) {
		t.Fatalf("font cap+1: %v", err)
	}
}

func TestFrontierBudgetConcurrentCharges(t *testing.T) {
	b := &Budget{MaxDecoded: 32}
	var accepted atomic.Int64
	var wg sync.WaitGroup
	for range 64 {
		wg.Go(func() {
			if b.ChargeDecoded(1) == nil {
				accepted.Add(1)
			}
		})
	}
	wg.Wait()
	if got := accepted.Load(); got != 32 {
		t.Fatalf("accepted %d charges, want 32", got)
	}
	if b.RemainingDecoded() != 0 {
		t.Fatal("budget reopened")
	}
}

func TestFrontierBudgetCancellationSticky(t *testing.T) {
	for _, mode := range []string{"stop", "interrupt", "deadline"} {
		t.Run(mode, func(t *testing.T) {
			b := &Budget{}
			if err := b.ChargePaint(1); err != nil {
				t.Fatalf("control: %v", err)
			}
			switch mode {
			case "stop":
				b.Stop()
			case "interrupt":
				b.Interrupt = func() bool { return true }
			case "deadline":
				b.Deadline = time.Now().Add(-time.Second)
			}
			if err := b.Err(); !errors.Is(err, ErrInterrupted) {
				t.Fatalf("cancel: %v", err)
			}
			b.Interrupt = nil
			b.Deadline = time.Time{}
			for _, charge := range []func(int64) error{b.ChargeOps, b.ChargeDecoded, b.ChargePixels, b.ChargePaint} {
				if err := charge(1); !errors.Is(err, ErrInterrupted) {
					t.Fatalf("sticky cancellation: %v", err)
				}
			}
		})
	}
}

// A configured MaxInt64 cap has no larger representable sentinel. Keep a
// separate overflow state so saturation cannot make zero work valid again.
func TestFrontierBudgetMaxInt64OverflowSticky(t *testing.T) {
	for _, name := range []string{"ops", "decoded", "pixels", "paint", "geometry"} {
		t.Run(name, func(t *testing.T) {
			b := &Budget{MaxOps: math.MaxInt64, MaxDecoded: math.MaxInt64, MaxPixels: math.MaxInt64, MaxPaint: math.MaxInt64, MaxGeometry: math.MaxInt64}
			charge := map[string]func(int64) error{"ops": b.ChargeOps, "decoded": b.ChargeDecoded, "pixels": b.ChargePixels, "paint": b.ChargePaint, "geometry": b.ChargeGeometry}[name]
			if err := charge(math.MaxInt64); err != nil {
				t.Fatalf("exact maximum: %v", err)
			}
			if err := charge(0); err != nil {
				t.Fatalf("zero at exact maximum: %v", err)
			}
			if err := b.Err(); err != nil {
				t.Fatalf("exact maximum error: %v", err)
			}
			if err := charge(1); !errors.Is(err, ErrBudget) {
				t.Fatalf("overflow: %v", err)
			}
			if err := charge(0); !errors.Is(err, ErrBudget) {
				t.Fatalf("zero after overflow: %v", err)
			}
			if err := b.Err(); !errors.Is(err, ErrBudget) {
				t.Fatalf("overflow must persist: %v", err)
			}
			if err := b.ChargeFont(); !errors.Is(err, ErrBudget) {
				t.Fatalf("overflow reopened another meter: %v", err)
			}
			if b.RemainingDecoded() != 0 {
				t.Fatal("overflowed task retained decode allowance")
			}
		})
	}
}
