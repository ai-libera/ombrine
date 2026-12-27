package js

import (
	"runtime"
	"testing"
	"weak"
)

func deadBranch(s *Shape, key string) weak.Pointer[Shape] {
	return weak.Make(s.withProp(wkey(key), pDefault))
}

func TestWeakShapeBranches(t *testing.T) {
	root := newRootShape()
	a, b := deadBranch(root, "a"), deadBranch(root, "b")
	live := root.withProp(wkey("live"), pDefault).withProp(wkey("leaf"), pDefault)
	for range 4 {
		runtime.GC()
	}
	if a.Value() != nil || b.Value() != nil {
		t.Error("root retained dead branches")
	}
	if root.withProp(wkey("live"), pDefault).withProp(wkey("leaf"), pDefault) != live {
		t.Error("lost live transition path")
	}
	for _, key := range []string{"a", "b"} {
		if root.withProp(wkey(key), pDefault).lookup(wkey(key)) != 0 {
			t.Fatal(key)
		}
	}
}
