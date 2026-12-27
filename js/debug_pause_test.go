package js

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// Only the session and Interrupt can be touched before RunScript returns.
func runLiveScript(t *testing.T, rt *Runtime, s *DebugSession, src string) <-chan error {
	t.Helper()
	t.Cleanup(s.Stop)
	done := make(chan error, 1)
	go func() { _, err := rt.RunScript("live.js", src); done <- err }()
	return done
}
func livePause(t *testing.T, s *DebugSession, done <-chan error) DebugStep {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		if step, ok := s.Paused(); ok {
			return step
		}
		select {
		case err := <-done:
			t.Fatalf("returned before pause: %v", err)
		case <-deadline:
			t.Fatal("missing pause")
		case <-time.After(time.Millisecond):
		}
	}
}
func liveResult(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("interpreter did not resume")
	}
	return nil
}
func debugLocalValue(step DebugStep, name string) string {
	for _, l := range step.Locals {
		if l.Name == name {
			return l.Value
		}
	}
	return ""
}
func TestDebugLiveStepping(t *testing.T) {
	const src = `function inner(n) {
  return n + 1;
}
function outer(x) {
  let total = x * 2;
  debugger;
  total = inner(total);
  return total;
}
if (outer(5)!==11) throw "wrong result";`
	for _, mode := range []string{"over", "into"} {
		t.Run(mode, func(t *testing.T) {
			rt := New()
			s := new(DebugSession)
			rt.StartDebugPause(s, [32]byte{}, 0)
			done := runLiveScript(t, rt, s, src)
			step := livePause(t, s, done)
			if step.Line != 6 || !step.Debugger || step.Arguments != "(5)" {
				t.Fatalf("marker: %+v", step)
			}
			if debugLocalValue(step, "total") != "10" || debugLocalValue(step, "x") != "5" {
				t.Fatalf("locals: %+v", step)
			}
			step.Locals[0].Name = "changed"
			snapshot, _ := s.Paused()
			if snapshot.Locals[0].Name == "changed" {
				t.Fatal("session snapshot aliased")
			}
			if s.Continue("bad") || !s.Continue("into") {
				t.Fatal("invalid command consumed pause")
			}
			step = livePause(t, s, done)
			if step.Line != 7 {
				t.Fatalf("before call: %+v", step)
			}
			s.Continue(mode)
			step = livePause(t, s, done)
			if mode == "into" {
				if !strings.HasPrefix(step.Stack, `"inner"`) {
					t.Fatalf("into: %+v", step)
				}
				s.Continue("out")
				step = livePause(t, s, done)
				if !strings.HasPrefix(step.Stack, `"outer"`) {
					t.Fatalf("out: %+v", step)
				}
				if step.Line == 7 {
					s.Continue("over")
					step = livePause(t, s, done)
				}
			}
			if step.Line != 8 || debugLocalValue(step, "total") != "11" {
				t.Fatalf("after call: %+v", step)
			}
			if !s.Continue("resume") {
				t.Fatal("resume failed")
			}
			if err := liveResult(t, done); err != nil {
				t.Fatal(err)
			}
			steps, active := rt.DebugTrace(s)
			if active || len(steps) < 3 {
				t.Fatalf("recorded: %+v, active=%v", steps, active)
			}
		})
	}
}
func TestDebugLiveLine(t *testing.T) {
	const src = `function test(n) {
  const captured = n + 1;
  const fn = () => captured;
  {
    let n=42; const get=()=>n;
    const o=new Proxy({}, {get(){throw 1}});
    return fn() + get();
  }
}
if(test(1)!==44) throw "wrong result";`
	rt := New()
	s := new(DebugSession)
	rt.StartDebugPause(s, DebugSourceID("live.js", src), 7)
	done := runLiveScript(t, rt, s, src)
	step := livePause(t, s, done)
	if step.Line != 7 || debugLocalValue(step, "captured") != "2" || debugLocalValue(step, "n") != "42" || debugLocalValue(step, "o") != "Object" {
		t.Fatalf("line: %+v", step)
	}
	s.Stop()
	if err := liveResult(t, done); err != nil {
		t.Fatal(err)
	}
}

func TestDebugLiveModuleBindings(t *testing.T) {
	rt, _, _ := newModuleRT(map[string]string{
		"dep.js": "export let increment = 2; export function bump() { increment++; }",
	})
	const src = `import {increment, bump} from './dep.js';
debugger;
bump();
function show() {
  debugger;
  {
    let increment = 99;
    debugger;
  }
}
show();`
	s := new(DebugSession)
	defer s.Stop()
	rt.StartDebugBreakpoint(s, [32]byte{}, 0)
	done := make(chan error, 1)
	go func() {
		_, err := rt.RunModule("main.js", src)
		done <- err
	}()
	for _, want := range []string{"2", "3", "99"} {
		step := livePause(t, s, done)
		if got := debugLocalValue(step, "increment"); got != want {
			t.Errorf("line %d: increment = %q, want %q (%+v)", step.Line, got, want, step.Locals)
		}
		s.Continue("resume")
	}
	if err := liveResult(t, done); err != nil {
		t.Fatal(err)
	}
}

// The lazy parser can discover pseudo-bindings through an arrow's
// summary in a different order than an eager walk of its body.
func TestDebugLivePseudoBindings(t *testing.T) {
	const src = `function outer(a, b) {
  const mid = () => {
    const nt = new.target === undefined;
    return [nt, arguments.length, this === globalThis].join();
  };
  debugger;
  return mid();
}
if (outer(1,2,3) !== "true,3,true") throw "wrong result";`
	rt := New()
	rt.ExpectDebugBytecode("live.js", src)
	s := new(DebugSession)
	rt.StartDebugPause(s, [32]byte{}, 0)
	done := runLiveScript(t, rt, s, src)
	step := livePause(t, s, done)
	for name, want := range map[string]string{"a": "1", "b": "2", "this": "Object", "arguments": "Object", "new.target": "undefined"} {
		if got := debugLocalValue(step, name); got != want {
			t.Errorf("%s=%q, want %q (%+v)", name, got, want, step.Locals)
		}
	}
	s.Continue("resume")
	if err := liveResult(t, done); err != nil {
		t.Fatal(err)
	}
	code := rt.DebugBytecode(DebugSourceID("live.js", src), src, 1, 0)
	if len(code.Rows) == 0 || code.Functions[code.Function].Name != "outer" {
		t.Errorf("missing bytecode after live pause: %+v", code.Functions)
	}
}

func TestDebugLiveInterrupt(t *testing.T) {
	rt := New()
	s := new(DebugSession)
	rt.StartDebugPause(s, [32]byte{}, 0)
	done := runLiveScript(t, rt, s, `let a=1; debugger; a=2;`)
	if step := livePause(t, s, done); debugLocalValue(step, "a") != "1" {
		t.Fatalf("global: %+v", step)
	}
	rt.Interrupt("closing")
	var ie *InterruptedError
	if err := liveResult(t, done); !errors.As(err, &ie) || ie.Reason != "closing" {
		t.Fatalf("interrupt: %v", err)
	}
	if _, ok := s.Paused(); ok {
		t.Fatal("still paused")
	}
	if _, err := rt.RunScript("check.js", `if(a!==1)throw "ran after interrupt"`); err != nil {
		t.Fatal(err)
	}
}
func TestDebugLiveTimeLimit(t *testing.T) {
	for _, src := range []string{"debugger; 1;", "debugger; while(true){}"} {
		rt := New()
		rt.SetTimeLimit(100 * time.Millisecond)
		s := new(DebugSession)
		rt.StartDebugPause(s, [32]byte{}, 0)
		done := runLiveScript(t, rt, s, src)
		livePause(t, s, done)
		time.Sleep(140 * time.Millisecond)
		if !s.Continue("resume") {
			t.Fatal("time limit fired while paused")
		}
		err := liveResult(t, done)
		if strings.Contains(src, "while") {
			var ie *InterruptedError
			if !errors.As(err, &ie) || ie.Reason != "time limit exceeded" {
				t.Fatalf("time limit not restored: %v", err)
			}
		} else if err != nil {
			t.Fatal(err)
		}
	}
}
