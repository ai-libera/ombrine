package regexp

import (
	"strings"
	"testing"
	"time"
)

// TestASCIIPureFilterStepBudget verifies that execASCIIPureFilter charges
// matchAt comparisons, enforces stepLimit without stride overshoot, and honors
// stepLimit on sticky pure-filter patterns.
func TestASCIIPureFilterStepBudget(t *testing.T) {
	// 32 branches of length 32 whose trailing bytes collide under 5-bit folding
	// ('a' & 0x1f == 'A' & 0x1f == 1), causing d==0 at every input position.
	branches := make([]string, 32)
	for i := range branches {
		branches[i] = strings.Repeat("a", 31) + "A"
	}
	pat := strings.Join(branches, "|")
	re := MustCompile(pat, "")
	if re.asciiFilter == nil || !re.asciiFilter.pureMatch {
		t.Fatalf("expected pureMatch asciiFilter, got %+v", re.asciiFilter)
	}

	// Case 1: small stepLimit on 4095 'a's must trip ErrStepLimit.
	inSmall := strings.Repeat("a", 4095)
	re.SetStepLimit(100)
	if _, err := re.ExecASCIIErr(inSmall, 0); err != ErrStepLimit {
		t.Fatalf("stepLimit=100 on 4095 'a's: got err=%v, want ErrStepLimit", err)
	}

	// Case 2: stepLimit=50000 on 100KB 'a's must trip ErrStepLimit quickly
	// (charging ~1024 comparisons per position instead of 1).
	inBig := strings.Repeat("a", 100_000)
	re.SetStepLimit(50_000)
	t0 := time.Now()
	_, errUTF16 := re.ExecErr(FromString(inBig), 0)
	dUTF16 := time.Since(t0)
	t1 := time.Now()
	_, errASCII := re.ExecASCIIErr(inBig, 0)
	dASCII := time.Since(t1)
	t.Logf("stepLimit=50000 on 100KB 'a's: UTF16=(%v, %v), ASCII=(%v, %v)", errUTF16, dUTF16, errASCII, dASCII)
	if errASCII != ErrStepLimit {
		t.Fatalf("stepLimit=50000 on 100KB 'a's: got err=%v, want ErrStepLimit", errASCII)
	}
	if dASCII > 10*dUTF16 && dASCII > 10*time.Millisecond*raceSlowdown {
		t.Fatalf("execASCIIPureFilter took %v vs UTF16 %v under stepLimit=50000", dASCII, dUTF16)
	}

	// Case 3: sticky pureFilter must also charge matchAt work against stepLimit.
	reSticky := MustCompile(pat, "y")
	reSticky.SetStepLimit(100)
	if _, err := reSticky.ExecASCIIErr(inSmall, 0); err != ErrStepLimit {
		t.Fatalf("sticky pureFilter stepLimit=100: got err=%v, want ErrStepLimit", err)
	}

	// Case 4: stride off-by-one overshoot on non-matching scan (no d==0 hits).
	// With limit=50000 and 100000 bytes, scanning past 50000 bytes must trip
	// ErrStepLimit rather than finishing at lim=99992 with err=nil.
	reDNA := MustCompile(`agggtaaa|tttaccct`, "ig")
	reDNA.SetStepLimit(50_000)
	if _, err := reDNA.ExecASCIIErr(strings.Repeat("c", 100_000), 0); err != ErrStepLimit {
		t.Fatalf("pureFilter stride overshoot (limit=50000 on 100KB 'c's): got err=%v, want ErrStepLimit", err)
	}

	// Case 5: match found only after scanning past stepLimit must still trip
	// ErrStepLimit instead of returning a match.
	reDNA.SetStepLimit(100)
	if m, err := reDNA.ExecASCIIErr(strings.Repeat("c", 3000)+"agggtaaa", 0); err != ErrStepLimit || m != nil {
		t.Fatalf("pureFilter match past stepLimit=100: got (%v, %v), want (nil, ErrStepLimit)", m, err)
	}
}

// TestASCIIPureLiteralStepBudget verifies that both sticky and non-sticky
// pureLiteral ASCII paths honor stepLimit and interrupt hooks.
func TestASCIIPureLiteralStepBudget(t *testing.T) {
	lit := strings.Repeat("a", 50_000)

	// Sticky matching input exceeds stepLimit=100.
	reSticky := MustCompile(lit, "y")
	if reSticky.pureLiteral != lit {
		t.Fatalf("expected pureLiteral")
	}
	reSticky.SetStepLimit(100)
	if _, err := reSticky.ExecASCIIErr(lit, 0); err != ErrStepLimit {
		t.Fatalf("sticky 50KB pureLiteral stepLimit=100: got err=%v, want ErrStepLimit", err)
	}

	// Sticky immediate mismatch must return (nil, nil) without tripping stepLimit.
	if m, err := reSticky.ExecASCIIErr("b"+lit[1:], 0); m != nil || err != nil {
		t.Fatalf("sticky 50KB pureLiteral immediate mismatch: got (%v, %v), want (nil, nil)", m, err)
	}

	// Sticky interrupt hook must be honored on long pureLiteral.
	reSticky.SetStepLimit(0)
	reSticky.SetInterrupt(func() bool { return true })
	if _, err := reSticky.ExecASCIIErr(lit, 0); err != ErrInterrupted {
		t.Fatalf("sticky 50KB pureLiteral interrupt: got err=%v, want ErrInterrupted", err)
	}

	// Non-sticky matching 50KB pureLiteral at offset 0 must also charge len(lit).
	reNonSticky := MustCompile(lit, "")
	reNonSticky.SetStepLimit(100)
	if _, err := reNonSticky.ExecASCIIErr(lit, 0); err != ErrStepLimit {
		t.Fatalf("non-sticky 50KB pureLiteral stepLimit=100: got err=%v, want ErrStepLimit", err)
	}
}

// TestASCIIMemSizeIncludesFilterSteps verifies that Regexp.MemSize accounts
// for the per-branch steps slices of asciiFilter.
func TestASCIIMemSizeIncludesFilterSteps(t *testing.T) {
	branches := make([]string, 32)
	for i := range branches {
		branches[i] = strings.Repeat("a", 31) + string(byte('A'+i%26))
	}
	re := MustCompile(strings.Join(branches, "|"), "")
	if re.asciiFilter == nil || !re.asciiFilter.pureMatch {
		t.Fatalf("expected pureMatch asciiFilter")
	}
	actualStepsBytes := 0
	for _, b := range re.asciiFilter.branches {
		actualStepsBytes += len(b.steps) * 32
	}
	got := re.MemSize()
	// Base program + filter shift table (1088) + actualStepsBytes must be reflected.
	baseWithoutFilter := 256 + len(re.prog)*208 + len(re.prefix)*2 + len(re.prefixLPS)*4 + len(re.asciiPrefix)
	filterTerm := got - baseWithoutFilter
	if filterTerm < 1088+actualStepsBytes {
		t.Fatalf("Regexp.MemSize() filter contribution = %d B, want >= %d B (steps=%d B)",
			filterTerm, 1088+actualStepsBytes, actualStepsBytes)
	}
}
