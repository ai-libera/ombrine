package js

import (
	"math"
	"testing"
	"time"
)

func TestMathSumPrecise(t *testing.T) {
	rt := New()
	cases := []struct {
		expr string
		want float64
		neg0 bool
		nan  bool
	}{
		{`Math.sumPrecise([])`, 0, true, false},
		{`Math.sumPrecise([-0])`, 0, true, false},
		{`Math.sumPrecise([-0, -0])`, 0, true, false},
		{`Math.sumPrecise([-0, 0])`, 0, false, false},
		{`Math.sumPrecise([0, -0])`, 0, false, false},
		{`Math.sumPrecise([1, 2, 3])`, 6, false, false},
		// Catastrophic cancellation: naive sum yields 0.
		{`Math.sumPrecise([1e20, 0.1, -1e20])`, 0.1, false, false},
		{`Math.sumPrecise([1e20, 0.1, 0.2, -1e20])`, 0.30000000000000004, false, false},
		// No intermediate overflow when exact sum is finite.
		{`Math.sumPrecise([1e308, 1e308, -1e308])`, 1e308, false, false},
		{`Math.sumPrecise([Number.MAX_VALUE, Number.MAX_VALUE, -Number.MAX_VALUE, -Number.MAX_VALUE])`, 0, false, false},
		// Overflow past float64 max rounds to Infinity, including exact half-ULP tie at MAX_VALUE.
		{`Math.sumPrecise([Number.MAX_VALUE, Number.MAX_VALUE])`, math.Inf(1), false, false},
		{`Math.sumPrecise([-Number.MAX_VALUE, -Number.MAX_VALUE])`, math.Inf(-1), false, false},
		{`Math.sumPrecise([Number.MAX_VALUE, 2 ** 970])`, math.Inf(1), false, false},
		{`Math.sumPrecise([Number.MAX_VALUE, 2 ** 970, -Number.MIN_VALUE])`, math.MaxFloat64, false, false},
		// Empty string is iterable and yields -0.
		{`Math.sumPrecise("")`, 0, true, false},
		// Exact tie-to-even rounding.
		{`Math.sumPrecise([1, 2 ** -53])`, 1, false, false},
		{`Math.sumPrecise([1, 2 ** -53, 2 ** -100])`, 1 + math.Ldexp(1, -52), false, false},
		{`Math.sumPrecise([1 + 2 ** -52, 2 ** -53])`, 1 + math.Ldexp(2, -52), false, false},
		// Subnormal exactness.
		{`Math.sumPrecise([Number.MIN_VALUE, Number.MIN_VALUE])`, 2 * math.SmallestNonzeroFloat64, false, false},
		{`Math.sumPrecise([Number.MIN_VALUE, -Number.MIN_VALUE])`, 0, false, false},
		// Infinities and NaN.
		{`Math.sumPrecise([Infinity, 1])`, math.Inf(1), false, false},
		{`Math.sumPrecise([-Infinity, 1])`, math.Inf(-1), false, false},
		{`Math.sumPrecise([Infinity, -Infinity])`, 0, false, true},
		{`Math.sumPrecise([NaN, 1])`, 0, false, true},
		{`Math.sumPrecise([Infinity, NaN])`, 0, false, true},
		// Generator iterable.
		{`Math.sumPrecise((function*(){ yield 1e20; yield 1; yield -1e20; })())`, 1, false, false},
	}
	for _, tc := range cases {
		v, err := rt.RunScript("test.js", tc.expr)
		if err != nil {
			t.Fatalf("%s: unexpected error: %v", tc.expr, err)
		}
		if !v.IsNumber() {
			t.Fatalf("%s: got non-number %v", tc.expr, v)
		}
		got := v.num
		if tc.nan {
			if !math.IsNaN(got) {
				t.Errorf("%s = %v, want NaN", tc.expr, got)
			}
			continue
		}
		if got != tc.want || math.Signbit(got) != tc.neg0 && tc.want == 0 {
			t.Errorf("%s = %g (signbit=%v), want %g (neg0=%v)", tc.expr, got, math.Signbit(got), tc.want, tc.neg0)
		}
	}

	// Descriptor, errors, and iterator closing.
	v, err := rt.RunScript("meta.js", `
		var out = [];
		out.push(Math.sumPrecise.name, Math.sumPrecise.length);
		for (var bad of [undefined, null, 123, ["1"], [1, "x"], [NaN, "x"], [Infinity, null]]) {
			try { Math.sumPrecise(bad); out.push("ok"); } catch (e) { out.push(e.name); }
		}
		var closed = false;
		var it = {
			[Symbol.iterator]() { return this; },
			i: 0,
			next() { return this.i++ === 0 ? { value: "bad", done: false } : { value: 1, done: false }; },
			return() { closed = true; return { done: true }; }
		};
		try { Math.sumPrecise(it); } catch (e) { out.push(e.name + ":" + closed); }
		out.join(",");
	`)
	if err != nil {
		t.Fatalf("meta: %v", err)
	}
	want := "sumPrecise,1,TypeError,TypeError,TypeError,TypeError,TypeError,TypeError,TypeError,TypeError:true"
	if v.StringValue() != want {
		t.Fatalf("meta = %q, want %q", v.StringValue(), want)
	}

	// Infinite iterable is interruptible.
	rt2 := New()
	rt2.SetTimeLimit(100 * time.Millisecond)
	_, err = rt2.RunScript("inf.js", `
		var inf = { [Symbol.iterator]() { return { next() { return { value: 1, done: false }; } }; } };
		Math.sumPrecise(inf);
	`)
	if !IsInterrupted(err) {
		t.Fatalf("infinite iterable: got %v, want InterruptedError", err)
	}
}
