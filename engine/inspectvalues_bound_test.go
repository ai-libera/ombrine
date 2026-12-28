package engine

import (
	"runtime"
	"strings"
	"testing"

	"browser/js"
)

// A Console result is converted only as far as its 64 KiB budget: a
// long page string (quoted at up to six bytes a unit) or an Error with a
// long own stack is not formatted in full before the cut. Not parallel:
// it measures the bytes allocated.
func TestInspectEvalValueBoundedFormatting(t *testing.T) {
	const limit = 64 << 10
	for _, tc := range []struct{ name, src string }{
		{"control string", `"\x00".repeat(4 << 20)`},
		{"error stack", `var e = new Error(); e.stack = "x".repeat(4 << 20); e`},
		{"non-ASCII string", `"é".repeat(4 << 20)`},
		{"rope", `"é".repeat(2 << 20) + "x".repeat(2 << 20)`},
		{"error message", `new Error("x".repeat(4 << 20))`},
		{"error name", `var e = new Error(); e.name = "é".repeat(4 << 20); e`},
		{"function name in the stack", `var f = function() { return new Error() }; Object.defineProperty(f, "name", {value: "é".repeat(4 << 20)}); f()`},
		{"method name in the stack", `var o = {}, k = "é".repeat(4 << 20); o[k] = function() { return new Error() }; o[k]()`},
		{"error without stack", `var e = new Error("x".repeat(4 << 20)); delete e.stack; e`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := js.New()
			v, err := rt.RunScript("value.js", tc.src)
			if err != nil {
				t.Fatal(err)
			}
			var got agentEvalResult
			var m0, m1 runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&m0)
			inspectEvalValue(rt, v, limit, func(r agentEvalResult) { got = r })
			runtime.ReadMemStats(&m1)
			if len(got.s) > limit || !strings.HasSuffix(got.s, "…") && !strings.HasSuffix(got.s, " (truncated)") {
				t.Errorf("result of %d bytes, want at most %d and cut", len(got.s), limit)
			}
			if n := m1.TotalAlloc - m0.TotalAlloc; n > 4<<20 { // was 140 MB for the control string
				t.Errorf("formatting allocated %d bytes for a %d-byte result", n, limit)
			}
		})
	}
}
