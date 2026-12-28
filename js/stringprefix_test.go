package js

import (
	"runtime"
	"testing"
)

// prefixGo returns the text of Substring(0, n): for flat ASCII and WTF-8
// strings, units-only strings and ropes, with surrogate pairs inside a
// leaf, across rope seams and at the bound, and lone surrogates. Each
// prefix is taken from a freshly built string (nothing flattened or
// converted yet) and compared with another fresh copy.
func TestStringPrefixGo(t *testing.T) {
	t.Parallel()
	rt := New()
	fresh := func(src string) *jsString {
		v, err := rt.RunScript("p.js", src)
		if err != nil {
			t.Fatal(err)
		}
		return v.str()
	}
	for _, src := range []string{
		`"abcdef"`,
		`"aé€😀b".repeat(3)`,
		`"é".repeat(40).substring(1)`,                             // units-only
		`"ab".repeat(30) + "é😀".repeat(30)`,                       // rope
		`"a".repeat(60) + "\ud83d" + ("\ude00" + "b".repeat(60))`, // pair across a seam
		`"é".repeat(30).substring(1) + "\ud83d" + "é".repeat(30).substring(1).replace("é", "\ude00")`,
		`"\ud800x" + "y\udc00".repeat(5)`,           // lone surrogates
		`String.fromCharCode(0xd800, 65, 66)`,       // lone high, units
		`String.fromCharCode(0xd83d, 0xde00, 0x41)`, // a pair from units
	} {
		n0 := fresh(src).n
		for n := 0; n <= n0+1; n++ {
			got := fresh(src).prefixGo(n)
			if want := fresh(src).Substring(0, n).GoString(); got != want {
				t.Fatalf("%s: prefix %d = %q, want %q", src, n, got, want)
			}
		}
	}
}

// prefixGo allocates for the prefix, not for the whole string. Not
// parallel: it measures the bytes allocated.
func TestStringPrefixGoAllocations(t *testing.T) {
	rt := New()
	for _, src := range []string{
		`"é".repeat(4 << 20)`,
		`"é".repeat(2 << 20) + "x".repeat(2 << 20)`,
		`"é".repeat(4 << 20).substring(1)`,
	} {
		v, err := rt.RunScript("big.js", src)
		if err != nil {
			t.Fatal(err)
		}
		var m0, m1 runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&m0)
		p := v.str().prefixGo(65536)
		runtime.ReadMemStats(&m1)
		if n := m1.TotalAlloc - m0.TotalAlloc; n > 1<<20 || len(p) == 0 {
			t.Errorf("%s: a %d-byte prefix allocated %d bytes", src, len(p), n)
		}
	}
}
