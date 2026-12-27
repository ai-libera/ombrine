package js

import (
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

func armDebugPoints(t *testing.T, rt *Runtime, s *DebugSession, points ...DebugBreakpoint) {
	t.Helper()
	t.Cleanup(s.Stop)
	if !s.SetBreakpoints(points) {
		t.Fatalf("invalid points: %+v", points)
	}
	rt.StartDebugBreakpoints(s)
}

func TestDebugBreakpointSet(t *testing.T) {
	const lib = `function helper(n) {
  const x = n + 1;
  return x;
}`
	const src = `function handle(ink,n) {
  const label = ink + n;
  const result = helper(n);
  return result;
}
if (handle("blue",1)!==2 || handle("red",2)!==3 || handle("green",3)!==4) throw "failed";`
	rt := New()
	if _, err := rt.RunScript("helper.js", lib); err != nil {
		t.Fatal(err)
	}
	s := new(DebugSession)
	var ready atomic.Uint64
	s.BeforePause = func() {
		if _, ok := s.Paused(); ok {
			t.Error("pause published before hook")
		}
		ready.Add(1)
	}
	id := DebugSourceID("live.js", src)
	a := DebugBreakpoint{SourceID: id, Line: 3, Condition: "n >= 2"}
	b := DebugBreakpoint{SourceID: DebugSourceID("helper.js", lib), Line: 2, Condition: "n > 1"}
	c := DebugBreakpoint{SourceID: id, Line: 4, Condition: `label === "red2"`}
	armDebugPoints(t, rt, s, a, b)
	done := runLiveScript(t, rt, s, src)
	hit := func(want DebugBreakpoint, n uint64) DebugStep {
		t.Helper()
		step := livePause(t, s, done)
		if step.Line != want.Line || step.SourceID != want.SourceID || step.Reason != "line" || step.Sequence != n || step.Hits != n || ready.Load() != n {
			t.Fatalf("hit %d: %+v", n, step)
		}
		return step
	}
	hit(a, 1)
	// Install another breakpoint while paused. The current line must not
	// pause again on resume. An explicit stop in the callee wins over Step over.
	if !s.SetBreakpoints([]DebugBreakpoint{b, c, a}) || !s.Continue("over") {
		t.Fatal("edit or step failed")
	}
	step := hit(b, 2)
	if len(step.Frames) != 3 || step.Frames[0].Function != "helper" || step.Frames[0].Arguments != "(2)" || step.Frames[0].SourceID != b.SourceID ||
		step.Frames[1].Function != "handle" || step.Frames[1].Name != "live.js" || step.Frames[1].Line != 3 ||
		step.Frames[1].SourceID != id || step.Frames[1].Arguments != `("red", 2)` || !strings.Contains(step.Frames[1].Source, "helper(n)") ||
		!slices.Contains(step.Frames[1].Locals, DebugLocal{"label", `"red2"`}) {
		t.Fatalf("caller snapshot: %+v", step.Frames)
	}
	step.Frames[1].Locals[0].Value = "changed"
	step.Frames[0].Function = "changed"
	if again, _ := s.Paused(); again.Frames[1].Locals[0].Value == "changed" || again.Frames[0].Function == "changed" {
		t.Fatal("frame alias")
	}
	s.Continue("resume")
	hit(c, 3)
	// Remove one location and keep both surviving counters.
	if !s.SetBreakpoints([]DebugBreakpoint{a, b}) || !s.Continue("resume") {
		t.Fatal("removal or resume failed")
	}
	hit(a, 4)
	s.Continue("resume")
	hit(b, 5)
	s.Stop()
	if err := liveResult(t, done); err != nil {
		t.Fatal(err)
	}
	if got := s.Breakpoints(); !slices.Equal(got, []DebugBreakpointStatus{{a, 2}, {b, 2}}) || !s.Stopped() {
		t.Fatalf("after stop: %+v", got)
	}
	history, active := rt.DebugTrace(s)
	if active || len(history) != 5 {
		t.Fatalf("history length=%d active=%t", len(history), active)
	}
	for _, step := range history {
		if step.Frames != nil {
			t.Fatal("history retained pause-only frames")
		}
	}
}

func TestDebugBreakpointSetValidation(t *testing.T) {
	src := DebugSourceID("test.js", "1;")
	s := new(DebugSession)
	all := make([]DebugBreakpoint, MaxDebugBreakpoints)
	for i := range all {
		all[i] = DebugBreakpoint{SourceID: src, Line: i + 1}
	}
	if !s.SetBreakpoints(all) {
		t.Fatal("full set refused")
	}
	want := s.Breakpoints()
	all[0].Line = 1234
	snapshot := s.Breakpoints()
	snapshot[0].Line = 1234
	if want[0].Line != 1 || !slices.Equal(s.Breakpoints(), want) {
		t.Fatal("aliased set")
	}
	for _, bad := range [][]DebugBreakpoint{
		nil, append(all, DebugBreakpoint{}), {{SourceID: src}}, {{Line: 1}}, {{SourceID: src, Line: -1}},
		{{Exception: true, Line: 1, SourceID: src}}, {{Exception: true}, {Exception: true}}, {{}, {Condition: "x"}},
		{{SourceID: src, Line: 1}, {SourceID: src, Line: 1, Condition: "arg"}},
		{{SourceID: src, Line: 1, Condition: "arg()"}},
	} {
		if s.SetBreakpoints(bad) || !slices.Equal(s.Breakpoints(), want) {
			t.Fatalf("invalid edit accepted: %+v", bad)
		}
	}
	s.Stop()
	if s.SetBreakpoints(all) {
		t.Fatal("stopped session revived")
	}
}

func TestDebugBreakpointSetMarker(t *testing.T) {
	const src = "let n=1;\ndebugger; debugger;\nn++;"
	rt := New()
	s := new(DebugSession)
	id := DebugSourceID("live.js", src)
	a := DebugBreakpoint{SourceID: id, Line: 2}
	b := DebugBreakpoint{SourceID: id, Line: 3}
	armDebugPoints(t, rt, s, a, DebugBreakpoint{})
	done := runLiveScript(t, rt, s, src)
	for _, reason := range []string{"line", "debugger"} {
		if step := livePause(t, s, done); !step.Debugger || step.Reason != reason || step.Line != 2 {
			t.Fatalf("marker: %+v", step)
		}
		if reason == "line" {
			if !s.SetBreakpoints([]DebugBreakpoint{a, {}, b}) {
				t.Fatal("edit failed")
			}
		}
		s.Continue("resume")
	}
	if step := livePause(t, s, done); step.Line != 3 || step.Hits != 3 {
		t.Fatalf("unexpected pause: %+v", step)
	}
	if got := s.Breakpoints(); got[0].Hits != 1 || got[1].Hits != 2 || got[2].Hits != 1 {
		t.Fatalf("counts: %+v", got)
	}
	s.Continue("resume")
	if err := liveResult(t, done); err != nil {
		t.Fatal(err)
	}
}

func TestDebugBreakpointSetEdits(t *testing.T) {
	const src = `let n=0;
debugger;
for (let i=0;i<5;i++) {
  n++;
  n+=2;
}
if (n!==15) throw "wrong result";`
	rt := New()
	s := new(DebugSession)
	armDebugPoints(t, rt, s, DebugBreakpoint{})
	done := runLiveScript(t, rt, s, src)
	if step := livePause(t, s, done); step.Reason != "debugger" {
		t.Fatal(step)
	}
	id := DebugSourceID("live.js", src)
	a := DebugBreakpoint{SourceID: id, Line: 4, Condition: "i === 2"}
	b := DebugBreakpoint{SourceID: id, Line: 5, Condition: "i >= 3"}
	if !s.SetBreakpoints([]DebugBreakpoint{a, b}) {
		t.Fatal("marker to line edit failed")
	}
	for i, want := range []struct {
		line  int
		index string
	}{{4, "2"}, {5, "3"}, {4, "4"}, {5, "4"}} {
		s.Continue("resume")
		step := livePause(t, s, done)
		if step.Line != want.line || debugLocalValue(step, "i") != want.index {
			t.Fatalf("iteration %d: %+v", i, step)
		}
		if i == 1 {
			a.Condition = "i === 4"
			if !s.SetBreakpoints([]DebugBreakpoint{a, b}) {
				t.Fatal("condition edit failed")
			}
		}
	}
	s.Continue("resume")
	if err := liveResult(t, done); err != nil {
		t.Fatal(err)
	}
	if got := s.Breakpoints(); !slices.Equal(got, []DebugBreakpointStatus{{a, 1}, {b, 2}}) {
		t.Fatalf("counters after condition edit: %+v", got)
	}
}

func TestDebugBreakpointSetWhileRunning(t *testing.T) {
	const src = `let n=0;
for (let i=0; i<5000; i++) {
  n++;
}
if (n!==5000) throw "wrong result";
debugger;`
	rt := New()
	s := new(DebugSession)
	armDebugPoints(t, rt, s, DebugBreakpoint{})
	done := runLiveScript(t, rt, s, src)
	unmatched := DebugBreakpoint{SourceID: DebugSourceID("live.js", src), Line: 3, Condition: "n < 0"}
	for i := 0; i < 80; i++ {
		points := []DebugBreakpoint{{}, unmatched}
		if i%2 == 0 {
			points = points[:1]
		}
		if !s.SetBreakpoints(points) || len(s.Breakpoints()) != len(points) {
			t.Fatal("live edit failed")
		}
	}
	if step := livePause(t, s, done); step.Reason != "debugger" || step.Line != 6 || s.Breakpoints()[0].Hits != 1 {
		t.Fatalf("lost marker: %+v", step)
	}
	s.Continue("resume")
	if err := liveResult(t, done); err != nil {
		t.Fatal(err)
	}
}

func TestDebugConditionForms(t *testing.T) {
	for _, text := range []string{"", " ", "value", "!done", "i<0", "i>=-3.5e2", "x === undefined", "value!==null", "arg === true", `étagère === "日\u672c"`, "label !== 'ink'"} {
		if !ValidDebugCondition(text) {
			t.Errorf("rejected %q", text)
		}
	}
	for _, text := range []string{"(x=1)", "obj.value", "obj['x']", "probe()", "x == 1", "x === y", "x > '0'", "x += 1", "x === foo()", "x !== {}", "v && y", "x;y", "x === 1e500", "x===1n", "v>", "42", "x !== '\xff'", strings.Repeat("x", 129), strings.Repeat(" ", 257)} {
		if ValidDebugCondition(text) {
			t.Errorf("accepted %q", text)
		}
	}
	for _, tc := range []struct {
		text string
		v    Value
		want bool
	}{
		{"arg", Number(1), true}, {"!arg", Undefined, true}, {"!arg", empty, false},
		{"arg === 0", String("0"), false}, {"arg <= 1", String("0"), false},
		{"arg > -5", Number(-4), true}, {"arg >= 3", Number(3), true},
		{"arg === '日本'", String("日本"), true}, {"arg !== 'x'", String(strings.Repeat("x", 4096)), true},
		{"arg === false", Bool(false), true}, {"arg !== undefined", Undefined, false},
		{"arg !== false", empty, false}, {"arg === null", Null, true},
	} {
		c, ok := parseDebugCondition(tc.text)
		if !ok || c.test(tc.v) != tc.want {
			t.Errorf("%q with %v", tc.text, tc.v)
		}
	}
}

func TestDebugConditionUsesSlotsOnly(t *testing.T) {
	const src = `let reads=0;
const obj = new Proxy({}, {get() {reads++; throw "unexpected property access"}});
function probe(n,box){
  const read = () => n;
  let m = 5;
  {
    const shadow = () => m;
    const mark = n;
    let m = n+1;
    if (box) reads+=0;
    return shadow()+read();
  }
}
probe(0,obj); probe(1,obj); probe(2,obj);
if (reads!==0) throw "side effect";`
	id := DebugSourceID("live.js", src)
	rt := New()
	s := new(DebugSession)
	armDebugPoints(t, rt, s,
		DebugBreakpoint{SourceID: id, Line: 8, Condition: "m !== 3"}, // shadowed and uninitialized
		DebugBreakpoint{SourceID: id, Line: 9, Condition: "n === 1"},
		DebugBreakpoint{SourceID: id, Line: 10, Condition: "box > 0"},
		DebugBreakpoint{SourceID: id, Line: 11, Condition: "m === 3"},
		DebugBreakpoint{SourceID: id, Line: 14, Condition: "!missing"},
	)
	done := runLiveScript(t, rt, s, src)
	for _, line := range []int{9, 11} {
		step := livePause(t, s, done)
		if step.Line != line {
			t.Fatalf("expected line %d, got %+v", line, step)
		}
		s.Continue("resume")
	}
	if err := liveResult(t, done); err != nil {
		t.Fatal(err)
	}
}

func TestDebugCallerPreviewLimit(t *testing.T) {
	const src = `function recurse(i){
  if (i===0) debugger;
  else recurse(i-1);
}
recurse(40);`
	rt := New()
	s := new(DebugSession)
	rt.StartDebugPause(s, [32]byte{}, 0)
	done := runLiveScript(t, rt, s, src)
	step := livePause(t, s, done)
	if len(step.Frames) != 12 || step.Frames[11].Arguments != "(11)" || step.Reason != "debugger" {
		t.Fatalf("deep callers: %+v", step.Frames)
	}
	for _, f := range step.Frames {
		if len(f.Locals) > 32 {
			t.Fatal("too many locals")
		}
	}
	s.Continue("resume")
	if err := liveResult(t, done); err != nil {
		t.Fatal(err)
	}
}

func TestDebugExceptionBreakpoints(t *testing.T) {
	const code = `let caught=0;
function boom(n) {
  try {
    for (const v of [n]) {
      throw new Error("failed");
    }
  } finally { caught++; }
}
const obj={get x(){boom(4)}};
try { obj.x; } catch (e) { caught++; }
try {
  null.someProperty;
} catch (e) { caught++; }
if (caught!==3) throw "wrong result";
throw "outer";`
	rt := New()
	s := new(DebugSession)
	armDebugPoints(t, rt, s, DebugBreakpoint{Exception: true})
	done := runLiveScript(t, rt, s, code)
	for i, want := range []struct {
		line int
		msg  string
	}{{5, "failed"}, {12, "TypeError"}, {15, "outer"}} {
		step := livePause(t, s, done)
		if step.Line != want.line || step.Reason != "exception" || !strings.Contains(step.Exception, want.msg) || step.Hits != uint64(i+1) {
			t.Fatalf("throw %d: %+v", i+1, step)
		}
		if i == 0 && (debugLocalValue(step, "n") != "4" || debugLocalValue(step, "v") != "4") {
			t.Fatalf("unwound before pause: %+v", step.Locals)
		}
		s.Continue("resume")
	}
	var ex *Exception
	if err := liveResult(t, done); !errors.As(err, &ex) || ex.Value.StringValue() != "outer" {
		t.Fatalf("lost throw: %v", err)
	}
	if pts := s.Breakpoints(); len(pts) != 1 || pts[0].Hits != 3 {
		t.Fatalf("duplicate stops: %+v", pts)
	}
}

func TestDebugExceptionInterrupted(t *testing.T) {
	rt := New()
	s := new(DebugSession)
	armDebugPoints(t, rt, s, DebugBreakpoint{Exception: true})
	done := runLiveScript(t, rt, s, `let resumed=false;try {throw 1;} catch(e){resumed=true;} finally{resumed=true;}`)
	livePause(t, s, done)
	rt.Interrupt("closing")
	var intr *InterruptedError
	if err := liveResult(t, done); !errors.As(err, &intr) || intr.Reason != "closing" || !s.Stopped() {
		t.Fatalf("interrupt lost: %v", err)
	}
	if v, err := rt.RunScript("read.js", "resumed"); err != nil || v != Bool(false) {
		t.Fatalf("ran catch/finally: %v, %v", v, err)
	}
}

func TestDebugExceptionPreview(t *testing.T) {
	const src = `let reads=0;
const e=new Error();
Object.defineProperty(e, "message", {get() {reads++; return "unexpected"}});
try {
  try {throw e;}
  catch (again) {throw again;}
} catch (caught) {if (caught!==e) throw "changed";}
try {throw "q".repeat(8192);} catch (_) {}
if (reads!==0) throw "getter called";`
	rt := New()
	s := new(DebugSession)
	armDebugPoints(t, rt, s, DebugBreakpoint{Exception: true})
	done := runLiveScript(t, rt, s, src)
	for _, line := range []int{5, 6, 8} {
		step := livePause(t, s, done)
		if step.Line != line || step.Reason != "exception" || strings.Contains(step.Exception, "unexpected") {
			t.Fatalf("exception on line %d: %+v", line, step)
		}
		if line == 8 && step.Exception != strings.Repeat("q", 512)+"…" {
			t.Fatalf("length of preview = %d", len(step.Exception))
		}
		s.Continue("resume")
	}
	if err := liveResult(t, done); err != nil {
		t.Fatal(err)
	}
}
