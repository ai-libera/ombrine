package js

import (
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestDebugBreakpointAcrossCalls(t *testing.T) {
	const code = `function click(n) {
  const x = n + 1;
  return x;
}`
	rt := New()
	if _, err := rt.RunScript("button.js", code); err != nil {
		t.Fatal(err)
	}
	s := new(DebugSession)
	rt.StartDebugBreakpoint(s, DebugSourceID("button.js", code), 2)
	// Exercise more unrelated work than the limit for a one-shot trace.
	// Neither another script with the same URL nor a fresh caller matches.
	if _, err := rt.RunScript("button.js", "0;\nfor(let i=0;i<200000;i++){}"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < debugMaxSources+10; i++ {
		if _, err := rt.RunScript("other.js", "0;\n1;"); err != nil {
			t.Fatal(err)
		}
	}
	var previous uint64
	for i, arg := range []string{"10", "20", "30"} {
		done := runLiveScript(t, rt, s, "click("+arg+")")
		step := livePause(t, s, done)
		if step.Line != 2 || step.Arguments != "("+arg+")" || step.Hits != uint64(i+1) || step.Sequence <= previous {
			t.Fatalf("hit %d: %+v", i, step)
		}
		if previous != 0 && s.ContinueAt(previous, "resume") {
			t.Fatal("late command claimed a new pause")
		}
		if i == 0 {
			s.ContinueAt(step.Sequence, "over")
			step = livePause(t, s, done)
			if step.Line != 3 || step.Hits != 1 {
				t.Fatalf("step counted as another hit: %+v", step)
			}
		}
		previous = step.Sequence
		if i == 1 {
			s.Continue("out")
			caller := livePause(t, s, done)
			if caller.Name != "live.js" || caller.Hits != step.Hits {
				t.Fatalf("step out missed the caller: %+v", caller)
			}
			// Step out of the outermost frame. The next callback must
			// still hit its breakpoint, without pausing in the caller.
			s.Continue("out")
		} else if !s.ContinueAt(step.Sequence, "resume") {
			t.Fatal("resume failed")
		}
		if err := liveResult(t, done); err != nil {
			t.Fatal(err)
		}
		if _, active := rt.DebugTrace(s); !active || len(rt.debug.ids) > debugMaxSources || rt.debug.point.code != nil {
			t.Fatal("lost breakpoint, retained callback code or exceeded the source identity budget")
		}
	}
	s.Stop()
	if err := liveResult(t, runLiveScript(t, rt, s, "click(40)")); err != nil {
		t.Fatal(err)
	}
	if _, active := rt.DebugTrace(s); active || rt.tracing || rt.debug.point != nil {
		t.Fatal("removed breakpoint remained active")
	}
}

func TestDebugBreakpointLoops(t *testing.T) {
	const code = `let sum = 0;
for (let i=0; i<70; i++) {
  sum += 1; sum += 2;
}
if(sum!==210) throw "wrong result";`
	rt := New()
	s := new(DebugSession)
	rt.StartDebugBreakpoint(s, DebugSourceID("live.js", code), 3)
	done := runLiveScript(t, rt, s, code)
	for i := 1; i <= 70; i++ {
		step := livePause(t, s, done)
		if step.Line != 3 || step.Hits != uint64(i) {
			t.Fatalf("loop visit %d: %+v", i, step)
		}
		if !s.Continue("resume") {
			t.Fatal("resume failed")
		}
	}
	if err := liveResult(t, done); err != nil {
		t.Fatal(err)
	}
	history, active := rt.DebugTrace(s)
	if !active || len(history) != debugMaxSteps || history[0].Hits != 7 || history[len(history)-1].Hits != 70 {
		t.Fatalf("history length=%d active=%t", len(history), active)
	}
}

func TestDebugBreakpointStatements(t *testing.T) {
	rt := New()
	s := new(DebugSession)
	rt.StartDebugBreakpoint(s, [32]byte{}, 0)
	for run := 0; run < 2; run++ {
		done := runLiveScript(t, rt, s, "debugger;\ndebugger;\n1;")
		a := livePause(t, s, done)
		if a.Line != 1 || !a.Debugger {
			t.Fatalf("first: %+v", a)
		}
		s.Continue("into")
		b := livePause(t, s, done)
		if b.Line != 2 || !b.Debugger || b.Hits != a.Hits+1 {
			t.Fatalf("second: %+v", b)
		}
		s.Continue("resume")
		if _, paused := s.Paused(); paused {
			t.Error("one debugger instruction trapped twice")
		}
		if err := liveResult(t, done); err != nil {
			t.Fatal(err)
		}
	}
	done := runLiveScript(t, rt, s, "debugger; debugger;")
	a := livePause(t, s, done)
	s.Continue("resume")
	b := livePause(t, s, done)
	if b.Column <= a.Column || b.Hits != a.Hits+1 {
		t.Fatalf("same-line statements: %+v %+v", a, b)
	}
	s.Stop()
	if err := liveResult(t, done); err != nil {
		t.Fatal(err)
	}
}

func TestDebugBreakpointAfterLongStep(t *testing.T) {
	rt := New()
	s := new(DebugSession)
	rt.StartDebugBreakpoint(s, [32]byte{}, 0)
	done := runLiveScript(t, rt, s, `function slow() {
  debugger;
  for (let i=0; i<200000; i++) {}
}
slow();
debugger;`)
	livePause(t, s, done)
	s.Continue("out")
	// The long loop consumes the step budget before the function
	// returns. The next explicit breakpoint must still pause.
	if next := livePause(t, s, done); next.Line != 6 || next.Hits != 2 || !next.Debugger {
		t.Fatalf("after step limit: %+v", next)
	}
	s.Continue("resume")
	if err := liveResult(t, done); err != nil {
		t.Fatal(err)
	}
}

func TestDebugBreakpointTimeout(t *testing.T) {
	rt := New()
	script, err := rt.Compile("timeout.js", `let count = 0;
for (let i=0; i<10; i++) { debugger; count++; }
if (count !== 10) throw "incomplete";`)
	if err != nil {
		t.Fatal(err)
	}
	// Use a virtual clock for the real one-minute pause deadline. Even
	// inside a loop, one timeout must let the rest of the script run.
	synctest.Test(t, func(t *testing.T) {
		rt.SetTimeLimit(time.Second)
		s := new(DebugSession)
		rt.StartDebugBreakpoint(s, [32]byte{}, 0)
		t0 := time.Now()
		if _, err := script.Run(); err != nil || time.Since(t0) != time.Minute {
			t.Fatalf("timeout: %v after %v", err, time.Since(t0))
		}
		if steps, active := rt.DebugTrace(s); active || len(steps) != 1 || !s.stopped.Load() {
			t.Fatal("timed out pause rearmed")
		}
	})
}

func TestDebugBreakpointInterrupted(t *testing.T) {
	rt := New()
	s := new(DebugSession)
	rt.StartDebugBreakpoint(s, [32]byte{}, 0)
	done := runLiveScript(t, rt, s, strings.Repeat("debugger;", 4))
	livePause(t, s, done)
	rt.Interrupt("closing")
	var ie *InterruptedError
	if err := liveResult(t, done); !errors.As(err, &ie) {
		t.Fatalf("interrupt: %v", err)
	}
	if _, active := rt.DebugTrace(s); active {
		t.Fatal("interrupted breakpoint still active")
	}
}

func TestDebugBreakpointNestedVisits(t *testing.T) {
	const src = `function recurse(n) {
  return n ? recurse(n - 1) + 1 : 0;
}
if (recurse(2) !== 2 || recurse(1) !== 1) throw "wrong result";`
	rt := New()
	s := new(DebugSession)
	rt.StartDebugBreakpoint(s, DebugSourceID("live.js", src), 2)
	done := runLiveScript(t, rt, s, src)
	for i, arg := range []string{"(2)", "(1)", "(0)", "(1)", "(0)"} {
		step := livePause(t, s, done)
		if step.Line != 2 || step.Arguments != arg || step.Hits != uint64(i+1) {
			t.Fatalf("visit %d: %+v", i+1, step)
		}
		s.Continue("resume")
	}
	if err := liveResult(t, done); err != nil {
		t.Fatal(err)
	}
}

func TestDebugBreakpointStepToCaller(t *testing.T) {
	const src = `function child() {
  return 7;
}
function parent() {
  let value = child();
  return value;
}
parent();`
	rt := New()
	s := new(DebugSession)
	rt.StartDebugBreakpoint(s, DebugSourceID("live.js", src), 5)
	done := runLiveScript(t, rt, s, src)
	for _, want := range []struct {
		line int
		mode string
	}{{5, "into"}, {2, "out"}, {5, "resume"}} {
		step := livePause(t, s, done)
		if step.Line != want.line || step.Hits != 1 {
			t.Fatalf("before %s: %+v", want.mode, step)
		}
		s.Continue(want.mode)
	}
	if err := liveResult(t, done); err != nil {
		t.Fatal(err)
	}
}

func TestDebugBreakpointSplitLoad(t *testing.T) {
	const src = `function size(a) {
  return a
    .length;
}
if (size([1]) !== 1 || size("ab") !== 2) throw "wrong result";`
	rt := New()
	s := new(DebugSession)
	rt.StartDebugBreakpoint(s, DebugSourceID("live.js", src), 2)
	done := runLiveScript(t, rt, s, src)
	for hit := uint64(1); hit <= 2; hit++ {
		if step := livePause(t, s, done); step.Line != 2 || step.Hits != hit || !strings.Contains(step.Source, "return a") {
			t.Fatalf("argument load: %+v", step)
		}
		s.Continue("over")
		if step := livePause(t, s, done); step.Line != 3 || step.Hits != hit || !strings.Contains(step.Source, ".length") {
			t.Fatalf("property read: %+v", step)
		}
		s.Continue("resume")
	}
	if err := liveResult(t, done); err != nil {
		t.Fatal(err)
	}
}

func TestDebugStepEndsAtJobBoundary(t *testing.T) {
	const src = `Promise.resolve().then(function first() { debugger; });
Promise.resolve().then(function second() { return 1; });
Promise.resolve().then(function third() { debugger; });`
	for _, keep := range []bool{false, true} {
		rt := New()
		if _, err := rt.RunScript("jobs.js", src); err != nil {
			t.Fatal(err)
		}
		s := new(DebugSession)
		t.Cleanup(s.Stop)
		if keep {
			rt.StartDebugBreakpoint(s, [32]byte{}, 0)
		} else {
			rt.StartDebugPause(s, [32]byte{}, 0)
		}
		done := make(chan error, 1)
		go func() { done <- rt.RunJobsErr() }()
		if first := livePause(t, s, done); first.Line != 1 || !first.Debugger {
			t.Fatalf("first callback: %+v", first)
		}
		s.Continue("over")
		if keep {
			if next := livePause(t, s, done); next.Line != 3 || !next.Debugger || next.Hits != 2 {
				t.Fatalf("next breakpoint: %+v", next)
			}
			s.Continue("resume")
		}
		if err := liveResult(t, done); err != nil {
			t.Fatal(err)
		}
		if _, active := rt.DebugTrace(s); active != keep {
			t.Fatalf("breakpoint active=%t, want %t", active, keep)
		}
	}
}

// Tracing must keep the original position of a throw and run each
// underlying operation once, including slow paths with user code.
func TestDebugTracingSuperinstructions(t *testing.T) {
	for op := opFThisGetProp; op <= opFDecLocal; op++ {
		first := debugOpcode[op]
		if first >= opFThisGetProp || opInfo[first].n != opInfo[op].n {
			t.Fatalf("invalid first operation for %s: %d", opInfo[op].name, first)
		}
	}
	const src = `function size(a) {
  return a
    .length;
}
let writes = 0, reads = 0;
const obj = {get length() { reads++; return 2; }, set x(v) { writes += v; }};
function check(o, n) {
  let total = 0;
  for (let i=0; i<n; i++) {
    o.x = 1;
    total += size(o);
  }
  return total;
}
if (check(obj,5) !== 10 || writes !== 5 || reads !== 5) throw "wrong result";
try { size(null); } catch (e) { e.stack; }`
	for _, tracing := range []bool{false, true} {
		rt := New()
		if tracing {
			s := new(DebugSession)
			t.Cleanup(s.Stop)
			rt.StartDebugBreakpoint(s, DebugSourceID("test.js", src), 100)
		}
		v, err := rt.RunScript("test.js", src)
		if err != nil || !strings.Contains(rt.ToGoString(v), "test.js:3:") {
			t.Fatalf("tracing=%t: %v, %v", tracing, rt.ToGoString(v), err)
		}
	}
}
