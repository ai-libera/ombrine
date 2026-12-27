package profile

import (
	"errors"
	"strings"
	"testing"
)

func TestInspectReplaceStorage(t *testing.T) {
	dir := t.TempDir()
	p := open(t, dir)
	defer p.Close()
	p.storage.limit = 20
	a := fill(t, p, "https://a.example", 5)
	b := fill(t, p, "https://b.example", 10)
	var changes []StorageChange
	sub := a.Subscribe(func(c StorageChange) { changes = append(changes, c) })
	defer sub.Cancel()
	for _, args := range [][3]string{{"missing", "", "new"}, {"k", "wrong", "new"}, {"k", "vvvv", "vvvv"}} {
		if ok, err := a.InspectReplace(args[0], args[1], args[2]); ok || err != nil {
			t.Errorf("stale or unchanged %q: %t, %v", args, ok, err)
		}
	}
	if ok, err := a.InspectReplace("k", "vvvv", strings.Repeat("x", 10)); ok || !errors.Is(err, ErrQuotaExceeded) {
		t.Errorf("expected no room for growth: %t %v", ok, err)
	}
	if b.Len() != 1 || a.Len() != 1 || len(changes) != 0 {
		t.Fatal("a rejected edit changed storage, sent an event or evicted another origin")
	}
	if ok, err := a.InspectReplace("k", "vvvv", "new-value"); !ok || err != nil {
		t.Fatalf("edit: %t %v", ok, err)
	}
	if len(changes) != 1 || changes[0] != (StorageChange{Key: "k", OldValue: "vvvv", NewValue: "new-value", URL: "https://a.example/"}) {
		t.Fatalf("unexpected edit notification %+v", changes)
	}
	if p.storage.total != 20 || b.Len() != 1 {
		t.Error("profile accounting or other origin changed")
	}
	if ok, err := a.InspectReplace("k", "new-value", ""); !ok || err != nil {
		t.Fatalf("empty value edit: %t %v", ok, err)
	}
	if got, had := a.Get("k"); !had || got != "" || p.storage.total != 11 {
		t.Error("empty value lost the key or miscounted its size")
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	r := open(t, dir)
	defer r.Close()
	if got, had := r.LocalStorage("https://a.example").Get("k"); !had || got != "" {
		t.Error("edited value did not persist")
	}
}

func TestInspectReplaceStorageAtomic(t *testing.T) {
	s := NewMemoryStorage("https://example.test")
	if err := s.Set("ink", "red"); err != nil {
		t.Fatal(err)
	}
	start, results := make(chan struct{}), make(chan bool, 2)
	for _, value := range []string{"turquoise", "blue"} {
		go func() {
			<-start
			ok, err := s.InspectReplace("ink", "red", value)
			results <- ok && err == nil
		}()
	}
	close(start)
	if a, b := <-results, <-results; a == b {
		t.Fatal("expected exactly one edit of the same snapshot")
	}
}
