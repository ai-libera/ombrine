package syntax

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestLabelChainLinearAndSemantics(t *testing.T) {
	// 20,000 distinct labels on one statement must fail at MaxDepth in O(MaxDepth)
	// time instead of scanning all remaining labels at each nesting level.
	var sb strings.Builder
	for i := 0; i < 20000; i++ {
		fmt.Fprintf(&sb, "l%d:", i)
	}
	sb.WriteByte(';')
	src := NewSource("labels-dos.js", sb.String())
	start := time.Now()
	_, err := ParseScript(src, ParseOptions{})
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected MaxDepth error for 20000 nested labels")
	}
	if elapsed > 100*time.Millisecond {
		t.Fatalf("20000 labels took %v (want < 100ms; O(N^2) lookahead)", elapsed)
	}

	// 800 distinct labels on a loop (under MaxDepth) must parse quickly and
	// mark every label in the chain as a loop label.
	sb.Reset()
	for i := 0; i < 800; i++ {
		fmt.Fprintf(&sb, "l%d:", i)
	}
	sb.WriteString("for(;;){ continue l0; continue l799; break l0; break l799; }")
	start = time.Now()
	_, err = ParseScript(NewSource("labels-800.js", sb.String()), ParseOptions{})
	elapsed = time.Since(start)
	if err != nil {
		t.Fatalf("800 valid loop labels failed: %v", err)
	}
	if elapsed > 100*time.Millisecond {
		t.Fatalf("800 valid loop labels took %v (want < 100ms)", elapsed)
	}

	// Semantics checks for label chains.
	valid := []struct {
		name   string
		src    string
		strict bool
	}{
		{"loop chain", "a: b: c: while (false) { continue a; continue b; continue c; break a; }", false},
		{"sloppy labelled func", "a: b: function f() {}", false},
		{"escaped labels", `\u0061: \u0062: for (;;) { continue a; break b; }`, false},
		{"arguments label", "arguments: for (;;) break arguments;", false},
	}
	for _, tc := range valid {
		if _, err := ParseScript(NewSource(tc.name, tc.src), ParseOptions{Strict: tc.strict}); err != nil {
			t.Errorf("%s: unexpected error: %v", tc.name, err)
		}
	}

	invalid := []struct {
		name   string
		src    string
		strict bool
	}{
		{"continue non-loop chain", "a: b: { continue a; }", false},
		{"dup in chain", "a: b: a: ;", false},
		{"dup across block", "a: { b: a: ; }", false},
		{"strict labelled func", "a: b: function f() {}", true},
		{"labelled func in if", "if (1) a: b: function f() {}", false},
		{"labelled generator", "a: b: function* g() {}", false},
	}
	for _, tc := range invalid {
		if _, err := ParseScript(NewSource(tc.name, tc.src), ParseOptions{Strict: tc.strict}); err == nil {
			t.Errorf("%s: expected SyntaxError, got nil", tc.name)
		}
	}
}
