package js

import (
	"fmt"
	"strings"
	"testing"
)

func TestEvalBodyReuse(t *testing.T) {
	rt := New()
	compile := func(src string, ctx evalContext) *FuncCode {
		t.Helper()
		fc, err := rt.compileEval(src, String(src), &ctx)
		if err != nil {
			t.Fatal(err)
		}
		return fc
	}
	ctx := evalContext{direct: true}
	src := "obj.x = 'ok'"
	a, b := compile(src, ctx), compile(src, ctx)
	if a.funcBody != b.funcBody || a == b || a.source == b.source || a.unit == b.unit || a.unit.eval == b.unit.eval || a.funcState == b.funcState {
		t.Fatal("expected one immutable body with fresh run state and provenance")
	}
	for _, other := range []evalContext{{}, {direct: true, strict: true}, {direct: true, inFunction: true}, {direct: true, inMethod: true}, {direct: true, inDerivedCtor: true}, {direct: true, inFieldInit: true}, {direct: true, paramNames: []string{"x"}}, {direct: true, privateNames: map[string]bool{"x": true}}} {
		if compile(src, other).funcBody == a.funcBody {
			t.Fatalf("shared with other context %+v", other)
		}
	}
	for _, s := range []string{"(function(){return 1})", strings.Repeat(" ", 129) + "1"} {
		if compile(s, ctx).funcBody == compile(s, ctx).funcBody {
			t.Fatal("cached ineligible code")
		}
	}
	for i := 0; i < maxEvalBodies+5; i++ {
		compile(fmt.Sprint(i), ctx)
	}
	if len(rt.vm.evalBodies) != maxEvalBodies || compile(src, ctx).funcBody != a.funcBody {
		t.Fatal("incorrect bounded cache")
	}
	rt.vm.resetIfIdle()
	if rt.vm.evalBodies != nil {
		t.Fatal("retained bodies while idle")
	}
}

func TestEvalBodyPolicy(t *testing.T) {
	rt := New()
	calls := 0
	rt.SetCompileStringsHook(func(r *CompileRequest) error {
		calls++
		if r.Kind != CompileDirectEval || r.Code != "x + 1" {
			t.Fatal("unexpected request")
		}
		if calls == 3 {
			return rt.NewError(EvalError, "policy changed")
		}
		return nil
	})
	v, e := rt.RunScript("policy.js", `
 function f(x) { return eval("x + 1") }
 let ok=f(2)===3&&f(4)===5;
 try {f(6);ok=false} catch(e){ok=ok&&e instanceof EvalError}
 ok && f(8)===9`)
	if e != nil || v != Bool(true) || calls != 4 || rt.vm.evalBodies != nil {
		t.Fatalf("result %v error %v calls %d", v, e, calls)
	}
}

func TestEvalBodySemantics(t *testing.T) {
	for name, src := range map[string]string{
		"bindings":  `function f(x) { eval("x += 2"); return x } return f(0)===2&&f(8)===10`,
		"accessor":  `let count=0,x={get a(){return ++count}};return eval("x.a")===1&&eval("x.a")===2`,
		"regexp":    `let a=eval("/a/g");a.test("a");return eval("/a/g").lastIndex===0`,
		"template":  "function tag(t){return t} return eval('tag`foo`')!==eval('tag`foo`')",
		"reentrant": `let n=0, obj={get x(){return ++n<4?eval("obj.x"):n}};return eval("obj.x")===4`,
		"strict":    `function loose(){return eval("with({x:1})x")}function strict(){"use strict";return eval("with({x:1})x")} if(loose()!==1)return false;try{strict()}catch(e){return e instanceof SyntaxError}`,
		"variables": `function f(x){eval("var y = x+2");return y}return f(1)===3&&f(5)===7`,
	} {
		t.Run(name, func(t *testing.T) {
			v, e := New().RunScript("evaluate.js", "(function(){"+src+"})()")
			if e != nil || v != Bool(true) {
				t.Fatalf("result %v error %v", v, e)
			}
		})
	}
}

func TestEvalBodyChangingPolicy(t *testing.T) {
	rt := New()
	const src = "40+2"
	compile := func() (*FuncCode, error) { return rt.compileEval(src, String(src), &evalContext{direct: true}) }
	first, err := compile()
	if err != nil {
		t.Fatal(err)
	}
	denied := fmt.Errorf("policy denied")
	rt.SetCompileStringsCheck(func() error { return denied })
	if _, err = compile(); err != denied {
		t.Fatal("cached source bypassed basic callback")
	}
	called := false
	rt.SetCompileStringsHook(func(req *CompileRequest) error {
		if req.Kind != CompileDirectEval || req.Code != src || req.BodyArg.Export() != src {
			t.Fatal("lost compile request")
		}
		called = true
		return nil
	})
	next, err := compile()
	if err != nil || !called || next.funcBody != first.funcBody {
		t.Fatal("detailed callback did not take precedence")
	}
	rt.SetCompileStringsHook(nil)
	if _, err = compile(); err != denied {
		t.Fatal("basic callback did not resume")
	}
}
