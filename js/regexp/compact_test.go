package regexp

import (
	"reflect"
	"strings"
	"testing"
)

func TestInstructionSize(t *testing.T) {
	if size := reflect.TypeOf(inst{}).Size(); size > 88 {
		t.Fatalf("instruction occupies %d bytes, want at most 88", size)
	}
}

func BenchmarkCompact(b *testing.B) {
	for _, tc := range []struct{ name, pat, flags, input string }{
		{"Email", `^[^\s@]+@[^\s@]+\.[^\s@]+$`, "", "alice+work@sub.example.org"},
		{"URL", `https?://([^/\s]+)(/[^\s]*)?`, "", strings.Repeat("text ", 80) + "https://example.org/path?q=1"},
		{"Split", `\s+`, "g", strings.Repeat("one two\tthree  four\n", 32)},
		{"Replace", `(\w+)=(\w+)`, "g", strings.Repeat("name=alice id=123 ", 32)},
		{"Property", `\p{Letter}+`, "gu", strings.Repeat("München 東京 Athens ", 32)},
	} {
		b.Run(tc.name+"/Match", func(b *testing.B) {
			benchGlobal(b, tc.pat, tc.flags, FromString(tc.input))
		})
		b.Run(tc.name+"/Compile", func(b *testing.B) {
			pat := FromString(tc.pat)
			flags, err := ParseFlags(tc.flags)
			if err != nil {
				b.Fatal(err)
			}
			var re *Regexp
			b.ReportAllocs()
			for b.Loop() {
				re, err = Compile(pat, flags)
				if err != nil {
					b.Fatal(err)
				}
			}
			n := cap(re.prog)
			for i := range re.prog {
				if re.prog[i].sub != nil {
					n++
				}
			}
			b.ReportMetric(float64(n)*float64(reflect.TypeOf(inst{}).Size()), "inst-B/re")
		})
	}
}

func TestCompactClassRun(t *testing.T) {
	for _, tc := range []struct {
		pat, flags string
		input      []uint16
		end        int
	}{
		{`[a😀]{2,3}😀`, "u", FromString("a😀😀"), 5},
		{`[a😀]{2,3}😀`, "u", FromString("a😀"), -1},
		{`[a😀]{0,2}😀`, "u", FromString("😀"), 2},
		{`[a😀]{1,2}`, "u", FromString("😀😀a"), 4},
		{`[^x]+x`, "u", []uint16{0xd800, 'a', 0xdc00, 'x'}, 4},
		{`[a-z]{9999999999999}`, "", FromString("abc"), -1},
	} {
		m := MustCompile(tc.pat, tc.flags+"y").Exec(tc.input, 0)
		if m == nil && tc.end != -1 || m != nil && m.Indices[0] != [2]int{0, tc.end} {
			t.Errorf("%s on %x: got %v, want end %d", tc.pat, tc.input, m, tc.end)
		}
	}
	re := MustCompile(`[ab]+`, "y")
	input := FromString(strings.Repeat("a", 3*checkEvery))
	re.SetStepLimit(checkEvery)
	if _, err := re.ExecErr(input, 0); err != ErrStepLimit {
		t.Fatalf("class step limit: %v", err)
	}
	re.SetStepLimit(0)
	re.SetInterrupt(func() bool { return true })
	if _, err := re.ExecErr(input, 0); err != ErrInterrupted {
		t.Fatalf("class interrupt: %v", err)
	}
}

func TestShortPrefixWindows(t *testing.T) {
	re := MustCompile("abcde", "")
	for _, offset := range []int{0, checkEvery, 2 * checkEvery} {
		for delta := -5; delta <= 5; delta++ {
			pos := 3 + offset + delta
			if pos < 3 {
				continue
			}
			input := FromString(strings.Repeat("x", pos) + "abcde")
			m := re.Exec(input, 3)
			if m == nil || m.Indices[0] != [2]int{pos, pos + 5} {
				t.Fatalf("prefix at %d: %v", pos, m)
			}
		}
	}
}

// A failed leading star scans its run again to skip redundant attempts.
// The second scan must keep polling even when the run spans many checks.
func TestLeadingStarRescanBudget(t *testing.T) {
	re := MustCompile(`[ab]+!`, "")
	input := FromString(strings.Repeat("a", 8*checkEvery))
	limit := int64(2*len(input) + checkEvery)
	re.SetStepLimit(limit)
	m := re.getMachine()
	defer re.putMachine(m)
	if _, err := re.search(m, nil, input, 0, &Match{}); err != ErrStepLimit {
		t.Fatalf("rescan: %v", err)
	}
	if m.steps > limit+checkEvery {
		t.Fatalf("rescan ran %d steps past budget", m.steps-limit)
	}
}
