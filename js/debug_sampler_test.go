package js

import (
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestDebugStackSampler(t *testing.T) {
	const name = "work.js"
	const src = `function work() {
  let total = 0;
  for (let i=0; i<100000; ++i) {
    total += i;
  }
  return total;
}
function outer() {
  let answer = work();
  return answer + 1;
}
outer();`
	rt := New()
	rt.ExpectDebugBytecode(name, src)
	var samples []DebugSample
	rt.SetStackSampler(func(s DebugSample) bool {
		samples = append(samples, s)
		return len(samples) < 8
	})
	v, err := rt.RunScript(name, src)
	if err != nil || rt.ToGoString(v) != "4999950001" || len(samples) != 8 || rt.sampler != nil || rt.dispatchHook {
		t.Fatalf("value %v, error %v, samples %d, hook %v", v, err, len(samples), rt.dispatchHook)
	}
	id := DebugSourceID(name, src)
	for i, s := range samples {
		if s.Truncated || len(s.Frames) != 3 || i > 0 && &s.Frames[0] == &samples[i-1].Frames[0] {
			t.Fatalf("missing or reused frames: %+v", s)
		}
		leaf, parent, script := s.Frames[0], s.Frames[1], s.Frames[2]
		if leaf.Name != "work" || leaf.Declaration.Line != 1 || leaf.Location.Line < 3 || leaf.Location.Line > 5 ||
			parent.Name != "outer" || parent.Declaration.Line != 8 || parent.Location.Line != 9 || script.Location.Line != 12 {
			t.Fatalf("wrong declaration, leaf or caller PC: %+v", s)
		}
		for _, f := range s.Frames {
			if f.Declaration.SourceID != id || f.Location.SourceID != id || f.Declaration.Column < 1 || f.Location.Column < 1 {
				t.Fatalf("missing source identity or column: %+v", f)
			}
		}
	}
}

func TestDebugStackSamplerLimits(t *testing.T) {
	rt := New()
	identifier := strings.Repeat("界", 60)
	src := "function " + identifier + "(n) { if(n) return " + identifier + "(n-1); for(let j=0;j<10000;j++){} }\n" + identifier + "(25)"
	rt.ExpectDebugBytecode("deep", src)
	var got DebugSample
	once := func(s DebugSample) bool { got = s; return false }
	rt.SetStackSampler(once)
	if _, err := rt.RunScript("deep", src); err != nil {
		t.Fatal(err)
	}
	if !got.Truncated || len(got.Frames) != 12 {
		t.Fatalf("stack depth: %d", len(got.Frames))
	}
	for _, f := range got.Frames {
		if !utf8.ValidString(f.Name) || len(f.Name) > 128 || !strings.HasSuffix(f.Name, "…") {
			t.Fatalf("invalid name %q", f.Name)
		}
	}
	// A registered caller cannot give an eval body a source identity.
	const ev = `eval("for(let i=0;i<10000;i++){}")`
	rt.ExpectDebugBytecode("ev", ev)
	rt.SetStackSampler(once)
	if _, err := rt.RunScript("ev", ev); err != nil || !got.Truncated || len(got.Frames) != 0 || rt.dispatchHook {
		t.Fatalf("eval sample: %+v, %v", got, err)
	}
}

func TestDebugStackSamplerNativeCaller(t *testing.T) {
	const code = `function work() {
  for(let i=0;i<10000;i++){}
}
[1].map(work);
42;`
	rt := New()
	rt.ExpectDebugBytecode("native", code)
	var got DebugSample
	rt.SetStackSampler(func(s DebugSample) bool { got = s; return false })
	if _, err := rt.RunScript("native", code); err != nil || len(got.Frames) != 2 || got.Frames[1].Location.Line != 4 {
		t.Fatalf("reentrant call site: %+v, %v", got, err)
	}
}

func TestDebugStackSamplerCadence(t *testing.T) {
	// Each debugger statement dispatches once. The second sample must
	// neither align with the first interval nor depend on the JS RNG.
	src := strings.Repeat("debugger;\n", 4*8192)
	var first [4]int
	for run := 0; run < 2; run++ {
		rt := New()
		rt.ExpectDebugBytecode("markers", src)
		state := rt.randState
		var lines [4]int
		n := 0
		rt.SetStackSampler(func(s DebugSample) bool {
			lines[n] = s.Frames[0].Location.Line
			n++
			return n < len(lines)
		})
		if _, err := rt.RunScript("markers", src); err != nil || n != len(lines) || rt.randState != state {
			t.Fatalf("markers %v, error %v", lines, err)
		}
		for i := 1; i < len(lines); i++ {
			if gap := lines[i] - lines[i-1]; gap < 4096 || gap >= 8192 {
				t.Fatalf("sample interval %d", gap)
			}
		}
		if lines[1]-lines[0] == lines[2]-lines[1] || run > 0 && lines != first {
			t.Fatalf("jitter: %v %v", first, lines)
		}
		first = lines
	}
}

func TestDebugStackSamplerBreakpoint(t *testing.T) {
	const code = "for(let i=0;i<10000;i++){}\nlet answer=42;\nanswer"
	rt := New()
	rt.ExpectDebugBytecode("live.js", code)
	calls := 0
	rt.SetStackSampler(func(DebugSample) bool { calls++; return false })
	s := new(DebugSession)
	rt.StartDebugBreakpoint(s, DebugSourceID("live.js", code), 2)
	done := runLiveScript(t, rt, s, code)
	stop := livePause(t, s, done)
	if stop.Line != 2 || !s.ContinueAt(stop.Sequence, "resume") {
		t.Fatal("sampling lost a breakpoint")
	}
	if err := liveResult(t, done); err != nil || calls != 1 || !rt.tracing || !rt.dispatchHook {
		t.Fatalf("disarming the sampler changed tracing: %d %v", calls, err)
	}
	rt.SetStackSampler(func(DebugSample) bool { calls++; return true })
	rt.ClearDebugTrace(s)
	if _, err := rt.RunScript("loop", "for(let i=0;i<10000;i++){}"); err != nil || calls <= 1 || rt.tracing {
		t.Fatalf("clearing the trace changed sampling: %d %v", calls, err)
	}
	before := calls
	rt.SetEntryProfiler(func(string) func() { rt.SetStackSampler(nil); return nil })
	if _, err := rt.RunScript("loop", "for(let i=0;i<10000;i++){}"); err != nil || calls != before || rt.dispatchHook {
		t.Fatal("clearing at entry left the sampler active")
	}
}

func TestDebugStackSamplerInterrupt(t *testing.T) {
	rt := New()
	rt.SetTimeLimit(2 * time.Second)
	rt.SetStackSampler(func(DebugSample) bool {
		rt.Interrupt("stop sampling")
		return false
	})
	_, err := rt.RunScript("spin", "while(true){}")
	var ie *InterruptedError
	if !errors.As(err, &ie) || ie.Reason != "stop sampling" || rt.dispatchHook {
		t.Fatalf("interruption: %v", err)
	}
	if _, err := rt.RunScript("fresh", "1 + 1"); err != nil {
		t.Fatal(err)
	}
	rt.SetMemoryLimit(8 << 20)
	calls := 0
	rt.SetStackSampler(func(DebugSample) bool { calls++; return true })
	_, err = rt.RunScript("limits", "for(let i=0;i<10000;i++){} new ArrayBuffer(16<<20)")
	if calls == 0 || !errors.As(err, &ie) || ie.Reason != oomReason {
		t.Fatalf("memory guard: %v (%d samples)", err, calls)
	}
}
