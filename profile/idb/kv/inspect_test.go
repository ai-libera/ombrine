package kv

import (
	"bytes"
	"testing"
)

func TestInspectPrefixLimits(t *testing.T) {
	s := OpenMemory(Options{})
	defer s.Close()
	tx := s.Begin()
	prefix := []byte("store/")
	for i := 0; i <= 50; i++ {
		key := append(bytes.Clone(prefix), byte(i))
		if i < 50 {
			key = append(key, make([]byte, 1024)...)
		}
		if err := tx.Put(key, []byte("data")); err != nil {
			t.Fatal(err)
		}
	}
	if rows, _, err := s.InspectPrefix(prefix); err != ErrTxnOpen || rows != nil {
		t.Fatal("returned uncommitted records")
	}
	if err := tx.Commit(false); err != nil {
		t.Fatal(err)
	}
	// Fifty oversized keys consume the whole probe budget. Do not advance
	// to a later small key, or allocate copies of all earlier keys.
	if rows, partial, err := s.InspectPrefix(prefix); err != nil || !partial || len(rows) > 0 {
		t.Fatalf("unexpected sample: %d rows, partial=%t err=%v", len(rows), partial, err)
	}
	if rows, partial, err := s.InspectPrefix([]byte("other/")); err != nil || partial || len(rows) > 0 {
		t.Fatal("escaped the requested prefix")
	}
}
