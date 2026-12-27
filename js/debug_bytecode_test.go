package js

import (
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func TestDebugBytecodeOptIn(t *testing.T) {
	rt := New()
	const name = "main.js"
	const src = "var count=0;\ncount++;\ndebugger;"
	id := DebugSourceID(name, src)
	if _, err := rt.RunScript(name, src); err != nil {
		t.Fatal(err)
	}
	if rt.bytecode != nil || rt.DebugBytecode(id, src, 0, 0).Found {
		t.Fatal("captured without opt-in")
	}
	rt.ExpectDebugBytecode(name, src)
	if _, err := rt.RunScript("eval", src); err != nil {
		t.Fatal(err)
	}
	if rt.DebugBytecode(id, src, 0, 0).Found || len(rt.bytecode.scripts) != 0 {
		t.Fatal("captured unrequested eval")
	}
	if _, err := rt.RunScript(name, src); err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	got := rt.DebugBytecode(id, src, -1, -1)
	if !got.Found || got.Function != 0 || got.Pages != 1 || len(got.Functions) != 1 || got.Truncated {
		t.Fatalf("missing root: %+v", got)
	}
	found := false
	for _, row := range got.Rows {
		if row.Opcode == "debugger" && row.Line == 3 && row.Column == 1 {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing source location: %+v", got.Rows)
	}
	if rt.DebugBytecode(id, "other", 0, 0).Found || rt.DebugBytecode(DebugSourceID("eval", src), src, 0, 0).Found {
		t.Fatal("source mismatch accepted")
	}
	got.Functions[0].Name = "changed"
	got.Rows[0].Opcode = "changed"
	if again := rt.DebugBytecode(id, src, 0, 0); again.Functions[0].Name == "changed" || again.Rows[0].Opcode == "changed" {
		t.Fatal("snapshot retained caller changes")
	}
	if v, err := rt.RunScript("eval", "count"); err != nil || rt.ToGoString(v) != "1" {
		t.Fatal("view executed script")
	}
	if rt.MeasureMemory() <= 0 {
		t.Fatal("memory walk failed")
	}
}

func TestDebugBytecodeLazy(t *testing.T) {
	const name = "shared.js"
	const src = `function add(n) {
  function double(x) { return x * 2; }
  return double(n) + 1;
}`
	id := DebugSourceID(name, src)
	pre := PrecompileScript(name, src, PrecompileOptions{})
	if pre.Err() != nil {
		t.Fatal(pre.Err())
	}
	// Exercise both freshly compiled and shared (adopted) lazy bodies.
	for range 2 {
		rt := New()
		rt.ExpectDebugBytecode(name, src)
		if _, err := rt.RunPrecompiled(pre); err != nil {
			t.Fatal(err)
		}
		before := rt.DebugBytecode(id, src, 1, 0)
		if len(before.Functions) < 2 || before.Functions[1].Name != "add" || before.Functions[1].Params != 1 {
			t.Fatalf("function metadata: %+v", before)
		}
		if lazyEnabled && (!before.Functions[1].Lazy || len(before.Rows) != 0) {
			t.Fatalf("view forced compilation: %+v", before)
		}
		if _, err := rt.RunScript("invoke", "add(5)"); err != nil {
			t.Fatal(err)
		}
		after := rt.DebugBytecode(id, src, 1, 0)
		if len(after.Functions) != 3 || after.Functions[1].Lazy || len(after.Rows) == 0 || after.Functions[2].Name != "double" || after.Functions[2].Line != 2 || after.Functions[2].Lazy {
			t.Fatalf("missing lazy updates: %+v", after)
		}
	}
}

func TestDebugBytecodeModule(t *testing.T) {
	const name = "module.js"
	const src = "export function plus(x) { return x + 1; }\nexport const value = plus(3);"
	rt := New()
	rt.ExpectDebugModuleBytecode(name, src)
	if _, err := rt.RunModule(name, src); err != nil {
		t.Fatal(err)
	}
	got := rt.DebugBytecode(DebugModuleSourceID(name, src), src, 1, 0)
	if !got.Found || len(got.Functions) != 2 || got.Functions[1].Name != "plus" || len(got.Rows) == 0 {
		t.Fatalf("module missing: %+v", got)
	}
}

func TestDebugBytecodeRerunLazy(t *testing.T) {
	if !lazyEnabled {
		t.Skip("requires lazy compilation")
	}
	const name, src = "repeat.js", "globalThis.f = function f(x) { return x + 1; };"
	rt := New()
	rt.ExpectDebugBytecode(name, src)
	pre := PrecompileScript(name, src, PrecompileOptions{})
	for range 2 {
		if _, err := rt.RunPrecompiled(pre); err != nil {
			t.Fatal(err)
		}
	}
	id := DebugSourceID(name, src)
	before := rt.DebugBytecode(id, src, 1, 0)
	if !before.Found || len(before.Functions) != 2 || !before.Functions[1].Lazy {
		t.Fatalf("expected a pending function: %+v", before)
	}
	if got, err := rt.RunScript("invoke", "f(41)"); err != nil || rt.ToGoString(got) != "42" {
		t.Fatalf("f(41) = %v, %v", got, err)
	}
	after := rt.DebugBytecode(id, src, 1, 0)
	if len(after.Rows) == 0 || after.Functions[1].Lazy {
		t.Fatalf("the second execution did not fill the listing: %+v", after)
	}
}

func TestDebugBytecodePages(t *testing.T) {
	rt := New()
	src := "var x=0;\n" + strings.Repeat("x++;\n", 5000)
	rt.ExpectDebugBytecode("long.js", src)
	if _, err := rt.RunScript("long.js", src); err != nil {
		t.Fatal(err)
	}
	id := DebugSourceID("long.js", src)
	first := rt.DebugBytecode(id, src, 0, 0)
	if !first.Truncated || !first.Functions[0].Truncated || first.Pages < 2 || len(first.Rows) != debugBytecodeRows {
		t.Fatalf("first page: %+v", first)
	}
	second := rt.DebugBytecode(id, src, 0, 1)
	if len(second.Rows) == 0 || second.Rows[0].PC <= first.Rows[len(first.Rows)-1].PC {
		t.Fatal("pages overlap")
	}
	last := rt.DebugBytecode(id, src, 1<<30, 1<<30)
	if last.Page != last.Pages-1 || len(last.Rows) == 0 || len(last.Rows) > debugBytecodeRows || last.Function != 0 {
		t.Fatalf("invalid last page: %+v", last)
	}
}

func TestDebugBytecodeFused(t *testing.T) {
	for pair, fused := range fusedOps {
		// Give every operand an identifiable value and put a sentinel at
		// the next instruction to catch both under- and over-reading.
		var code []int32
		var want []string
		for _, op := range pair {
			code = append(code, op)
			var part []string
			for range opInfo[op].n {
				part = append(part, strconv.Itoa(len(code)))
				code = append(code, int32(len(code)))
			}
			if len(part) > 0 {
				want = append(want, strings.Join(part, " "))
			}
		}
		code = append(code, opInt, 211)
		fuse(code)
		if code[0] != fused || bytecodeWidth(code, 0) != 1+opInfo[pair[0]].n || bytecodeOperands(code, 0) != strings.Join(want, " + ") {
			t.Fatalf("%s: %v operands %q", opInfo[fused].name, code, bytecodeOperands(code, 0))
		}
	}
	for _, tc := range []struct {
		code []int32
		want string
	}{
		{[]int32{opGetLocal, 3, opGetLocal, 4, opGetElem}, "3 + 4"},
		{[]int32{opGetLocal, 3, opGetLocal, 4, opLt, opJumpIfFalse, 11}, "3 + 4 + 11"},
		{[]int32{opGetLocal, 3, opGetLocal, 4, opLe, opJumpIfFalse, 11}, "3 + 4 + 11"},
		{[]int32{opGetLocal, 3, opInt, -5, opLt, opJumpIfFalse, 11}, "3 + -5 + 11"},
		{[]int32{opGetLocal, 3, opInc, opPutLocal, 3}, "3 + 3"},
		{[]int32{opGetLocal, 3, opDec, opPutLocal, 3}, "3 + 3"},
	} {
		fuse(tc.code)
		if got := bytecodeOperands(tc.code, 0); got != tc.want {
			t.Errorf("%v: got %q want %q", tc.code, got, tc.want)
		}
		for n := 1; n < len(tc.code); n++ {
			_ = bytecodeOperands(tc.code[:n], 0)
		}
	}
}

func TestDebugBytecodeArchiveBudget(t *testing.T) {
	rt := New()
	const scripts = 6
	for i := range scripts {
		src := uncalledScript(150) + strings.Repeat("0;\n", 5000)
		name := "batch" + strconv.Itoa(i)
		rt.ExpectDebugBytecode(name, src)
		if _, err := rt.RunScript(name, src); err != nil {
			t.Fatal(err)
		}
		s := rt.DebugBytecode(DebugSourceID(name, src), src, 0, 0)
		if len(s.Functions) > debugBytecodePerScript || s.Found && !s.Truncated {
			t.Fatalf("unbounded script: %d", len(s.Functions))
		}
	}
	a := rt.bytecode
	if a.count > debugBytecodeFunctions || rt.DebugBytecodeBytes() > DebugBytecodeLimit {
		t.Fatalf("unbounded archive: %d functions, %d bytes", a.count, a.bytes)
	}
	if rt.MeasureMemory() <= 0 {
		t.Fatal("memory walk failed with pending lazy bodies")
	}
}

func TestDebugBytecodeTargetsAndNames(t *testing.T) {
	rt := New()
	const name = "branch.js"
	src := "function read(a){ return a.flag; }\nvar obj={flag:0};\nif(read(obj)){\n" + strings.Repeat("obj.flag++;\n", 90) + "}\nobj.flag=1;"
	id := DebugSourceID(name, src)
	if rt.DebugBytecodeBytes() != 0 {
		t.Fatal("unarmed runtime reported bytecode")
	}
	rt.ExpectDebugBytecode(name, src)
	if _, err := rt.RunScript(name, src); err != nil {
		t.Fatal(err)
	}
	if rt.DebugBytecodeBytes() <= 0 {
		t.Fatal("missing bytecode accounting")
	}
	root := rt.DebugBytecode(id, src, 0, 0)
	var global, forward bool
	for _, row := range root.Rows {
		if row.Opcode == "getglobal" && row.Name == "obj" {
			global = true
		}
		if row.TargetPage > 0 {
			target := rt.DebugBytecode(id, src, 0, row.TargetPage)
			for _, dest := range target.Rows {
				if dest.PC == row.Target {
					forward = true
				}
			}
		}
	}
	if !global || !forward {
		t.Fatalf("global=%v forward=%v", global, forward)
	}
	fn := rt.DebugBytecode(id, src, 1, 0)
	for _, row := range fn.Rows {
		if row.Opcode == "f:getarg+getprop" && row.Name == "flag" && row.Target == -1 && row.TargetPage == -1 {
			return
		}
	}
	t.Fatalf("no fused property label: %+v", fn.Rows)
}

func TestDebugBytecodeFusedDestinations(t *testing.T) {
	for _, code := range [][]int32{
		{opFLtJumpF, opJumpIfFalse, 0},
		{opFEnvJumpTK, 2, 0, opJumpIfTrueKeep, 0},
		{opFLocalLtLocalJumpF, 2, opGetLocal, 3, opFLtJumpF, opJumpIfFalse, 0},
		{opFLocalLeLocalJumpF, 2, opGetLocal, 3, opFLeJumpF, opJumpIfFalse, 0},
		{opFLocalIntLtJumpF, 2, opInt, 3, opFLtJumpF, opJumpIfFalse, 0},
	} {
		fn := bytecodeFunction{code: code}
		if dst, page := fn.destination(0, []int{0}); dst != 0 || page != 0 {
			t.Errorf("%v lost target at pc 0", code)
		}
		code[len(code)-1] = int32(len(code) - 1)
		if dst, page := fn.destination(0, []int{0}); dst != -1 || page != -1 {
			t.Errorf("%v linked an operand", code)
		}
		fn.code = code[:len(code)-1]
		if dst, page := fn.destination(0, []int{0}); dst != -1 || page != -1 {
			t.Errorf("%v linked truncated operand", code)
		}
	}
}

func TestDebugBytecodeAt(t *testing.T) {
	rt := New()
	src := "function add(n) {\n" + strings.Repeat(" n++;\n", 110) + " return n * 2;\n}\nadd(2);"
	id := DebugSourceID("test.js", src)
	rt.ExpectDebugBytecode("test.js", src)
	before := rt.DebugBytecodeRevision()
	if _, err := rt.RunScript("test.js", src); err != nil {
		t.Fatal(err)
	}
	if before == rt.DebugBytecodeRevision() {
		t.Fatal("capture did not advance revision")
	}
	revision := rt.DebugBytecodeRevision()
	got := rt.DebugBytecodeAt(id, src, strings.Index(src, "return"))
	if !got.Found || got.Function != 1 || got.Page == 0 || got.MatchPC < 0 || len(got.Rows) == 0 {
		t.Fatalf("wrong position: %+v", got)
	}
	found := false
	for _, r := range got.Rows {
		if r.PC == got.MatchPC && r.Line == 112 {
			found = true
		}
	}
	if !found || rt.DebugBytecodeRevision() != revision {
		t.Fatal("selection or revision changed", got.MatchPC, got.Rows)
	}
	call := rt.DebugBytecodeAt(id, src, strings.Index(src, "add(2)"))
	if call.Function != 0 || call.MatchPC < 0 {
		t.Fatal(call)
	}
}
