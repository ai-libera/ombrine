package regexp

import (
	"strings"
	"testing"
)

func TestStickyReject(t *testing.T) {
	for _, flags := range []string{"y", "iuy"} {
		for _, pattern := range []string{"a", "(B)", "x|yz|[ab]+", "[a-c]{2,3}", "[0-9]+", "((a))", ".", "abc", strings.Repeat("a", 600), "(?=a+)b", "a?", "^(?:abc|xyz)", "(a*)\\1", "(?<=x)a", "[^X]", "(?:[a-z]*)|x", "\\p{ID_Start}+"} {
			r := MustCompile(pattern, flags)
			r.SetStepLimit(1)
			r.SetInterrupt(func() bool { return true })
			for i := 0; i < 128; i++ {
				if !r.stickyReject(byte(i)) {
					continue
				}
				input := "x" + string(rune(i)) + strings.Repeat("a", 650)
				m := r.getMachine()
				ok, e := r.searchASCII(m, nil, input, 1, &Match{})
				r.putMachine(m)
				if ok || e != nil {
					t.Fatalf("/%s/%s byte %d incorrectly rejected, match=%v err=%v", pattern, flags, i, ok, e)
				}
			}
		}
	}
	r := MustCompile("(?=a+)b", "y")
	r.SetStepLimit(1)
	if _, e := r.ExecASCIIErr(strings.Repeat("a", 9000), 0); e != ErrStepLimit {
		t.Fatalf("expected lookahead limit, got %v", e)
	}
}
