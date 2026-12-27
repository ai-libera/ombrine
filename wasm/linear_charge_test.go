package wasm

import (
	"sync/atomic"
	"testing"
)

func TestLinearChargeBeforeAllocation(t *testing.T) {
	var live atomic.Int64
	s := NewStore(Config{ChargeLinear: func(delta int64) error {
		if live.Add(delta) > 3*PageSize {
			live.Add(-delta)
			return ErrMemoryLimit
		}
		return nil
	}})
	defer s.Release()
	m, err := s.NewMemory(MemoryType{Limits: Limits{Min: 2}})
	if err != nil {
		t.Fatal(err)
	}
	// The geometric reservation fails, the exact one fits.
	if _, ok := m.Grow(1); !ok {
		t.Fatal("exact growth failed")
	}
	if _, ok := m.Grow(1); ok || m.Pages() != 3 || s.MemoryUsed() != 3*PageSize || live.Load() != 3*PageSize {
		t.Fatal("failed growth changed memory or charges")
	}
	if _, err := s.NewMemory(MemoryType{Limits: Limits{Min: 1}}); err != ErrMemoryLimit {
		t.Fatalf("new memory beyond host limit: %v", err)
	}
}
