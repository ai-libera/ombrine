package js

import (
	"strings"
	"testing"
)

func TestDebugTraceModuleGoal(t *testing.T) {
	const name = "same.js"
	const src = `let count = 0;
globalThis.handler = function handler() {
  count++;
  return count;
};`
	rt := New()
	s := new(DebugSession)
	id := DebugModuleSourceID(name, src)
	rt.StartDebugLine(s, id, 3)
	if _, err := rt.RunScript(name, src); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.RunScript("invoke", "handler()"); err != nil {
		t.Fatal(err)
	}
	if steps, active := rt.DebugTrace(s); len(steps) != 0 || !active {
		t.Fatalf("classic script matched a module line: %+v, active %t", steps, active)
	}
	if _, err := rt.RunModule(name, src); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.RunScript("invoke", "handler()"); err != nil {
		t.Fatal(err)
	}
	if steps, _ := rt.DebugTrace(s); len(steps) == 0 || steps[0].SourceID != id || steps[0].Line != 3 {
		t.Fatalf("module callback missed its source line: %+v", steps)
	}
}

func TestDebugTrace(t *testing.T) {
	rt := New()
	s := new(DebugSession)
	rt.StartDebugTrace(s, true)
	src := `function inner(n, o) {
 debugger;
 n++;
 return n;
}
function outer() {
 return inner(41, new Proxy({}, {get(){throw 1}}));
}
outer();`
	v, err := rt.RunScript("demo.js", src)
	if err != nil || rt.ToGoString(v) != "42" {
		t.Fatalf("script: %v %v", v, err)
	}
	steps, active := rt.DebugTrace(s)
	if !active || len(steps) < 3 || !steps[0].Debugger || !strings.Contains(steps[0].Source, "debugger;") || !strings.Contains(steps[0].Stack, `"demo.js":2:`) || !strings.Contains(steps[0].Stack, "outer") || steps[0].Arguments != "(41, Object)" {
		t.Fatalf("trace: %+v", steps)
	}
	if other, _ := rt.DebugTrace(new(DebugSession)); len(other) != 0 {
		t.Fatal("trace visible to another session")
	}
	s.Stop()
	if _, err := rt.RunScript("after", "debugger;"); err != nil || rt.tracing {
		t.Fatal(err)
	}
	if kept, active := rt.DebugTrace(s); active || len(kept) != len(steps) {
		t.Fatal("stopped recording changed")
	}
}

func TestDebugTraceBound(t *testing.T) {
	rt := New()
	s := new(DebugSession)
	rt.StartDebugTrace(s, false)
	if _, err := rt.RunScript("loop", "for(let i=0;i<200;i++){\n debugger;\n}"); err != nil {
		t.Fatal(err)
	}
	if steps, active := rt.DebugTrace(s); len(steps) != 64 || active {
		t.Fatalf("steps=%d active=%v", len(steps), active)
	}
	rt.ClearDebugTrace(s)
	if steps, _ := rt.DebugTrace(s); len(steps) != 0 {
		t.Fatal("trace retained")
	}
}

func TestDebugLine(t *testing.T) {
	rt := New()
	s := new(DebugSession)
	const name = "page.html"
	const src = "function plusOne(n) {\n n++;\n return n;\n}"
	id := DebugSourceID(name, src)
	if _, err := rt.RunScript(name, src); err != nil {
		t.Fatal(err)
	}
	rt.StartDebugLine(s, id, 2)
	// Separate inline scripts may have the same URL. Neither an unrelated
	// debugger statement nor the right text in another file should match.
	for _, script := range [][2]string{{name, "0;\ndebugger;"}, {"other.html", src}, {"caller.js", "plusOne(1)"}} {
		if _, err := rt.RunScript(script[0], script[1]); err != nil {
			t.Fatal(err)
		}
	}
	if steps, active := rt.DebugTrace(s); !active || len(steps) != 0 {
		t.Fatalf("unrelated line matched: %+v", steps)
	}
	if _, err := rt.RunScript(name, src); err != nil {
		t.Fatal(err)
	}
	v, err := rt.RunScript("caller.js", "plusOne(12)")
	if err != nil || rt.ToGoString(v) != "13" {
		t.Fatalf("call: %v %v", v, err)
	}
	steps, _ := rt.DebugTrace(s)
	if len(steps) < 2 || steps[0].SourceID != id || steps[0].Name != name || steps[0].Line != 2 || steps[0].Source != " n++;" || steps[1].Line != 3 {
		t.Fatalf("line trigger: %+v", steps)
	}
}

func TestDebugLineMiss(t *testing.T) {
	rt := New()
	s := new(DebugSession)
	const src = "for(let i=0;i<200000;i++){}"
	rt.StartDebugLine(s, DebugSourceID("loop", src), 2)
	if _, err := rt.RunScript("loop", src); err != nil {
		t.Fatal(err)
	}
	if steps, active := rt.DebugTrace(s); active || len(steps) != 0 {
		t.Fatalf("line search did not expire: %+v", steps)
	}
}

func TestDebugSourceIdentity(t *testing.T) {
	if DebugSourceID("a", "bc") == DebugSourceID("ab", "c") {
		t.Fatal("ambiguous name and source")
	}
	if DebugSourceID("x", strings.Repeat("x", debugMaxText+1)) != [32]byte{} {
		t.Fatal("oversized source linked")
	}
	rt := New()
	s := new(DebugSession)
	rt.StartDebugTrace(s, true)
	const src = "0;\u2028/*😀*/debugger;\u20291;"
	if _, err := rt.RunScript("file.js", src); err != nil {
		t.Fatal(err)
	}
	steps, _ := rt.DebugTrace(s)
	if len(steps) == 0 || steps[0].Column != 7 || steps[0].Line != 2 || steps[0].Source != "/*😀*/debugger;" || steps[0].SourceID != DebugSourceID("file.js", src) {
		t.Fatalf("Unicode location: %+v", steps)
	}
}

func TestDebugLineBounds(t *testing.T) {
	rt := New()
	s := new(DebugSession)
	rt.StartDebugLine(s, [32]byte{}, 1)
	if rt.tracing {
		t.Fatal("accepted a missing source identity")
	}
	rt.StartDebugLine(s, DebugSourceID("test", "debugger;"), 1)
	for i := 0; i < 128; i++ {
		if _, err := rt.RunScript("same", "0;"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := rt.RunScript("test", "debugger;"); err != nil {
		t.Fatal(err)
	}
	if steps, active := rt.DebugTrace(s); active || len(steps) != 0 {
		t.Fatal("line search did not expire after 128 distinct scripts")
	}
}

func TestDebugSourceLongLine(t *testing.T) {
	rt := New()
	s := new(DebugSession)
	rt.StartDebugTrace(s, true)
	text := strings.Repeat("😀", 100)
	src := "/*" + text + "*/debugger;/*" + text + "*/"
	if _, err := rt.RunScript("long", src); err != nil {
		t.Fatal(err)
	}
	steps, _ := rt.DebugTrace(s)
	if len(steps) == 0 || len(steps[0].Source) > 400 || strings.ContainsRune(steps[0].Source, '�') || !strings.Contains(steps[0].Source, "debugger;") {
		t.Fatalf("clipped source: %+v", steps)
	}
}
