package js

import (
	"fmt"
	"testing"
)

func TestEvalAccess(t *testing.T) {
	rt := New()
	_, err := rt.RunScript("globals.js", "let table={nested:{value:5}}, x=1; var y=7; const frozen=9;")
	if err != nil {
		t.Fatal(err)
	}
	vm := rt.vm
	ctx := &evalContext{direct: true}
	run := func(src string, expected Value, hit bool) {
		t.Helper()
		_, e := rt.compileEval(src, String(src), ctx)
		if e != nil {
			t.Fatal(e)
		}
		v, ok := vm.evalAccess(nil, ctx, src)
		if ok != hit || v != expected {
			t.Fatalf("%s = %v, hit %v", src, v, ok)
		}
	}
	run("table.nested.value", Int(5), true)
	run("x = table.nested.value", Int(5), true)
	run("table.nested.value = y", Int(7), true)
	run("x", Int(5), true)
	run("y = x", Int(5), true)
	run("y", Int(5), true)
	run("table.nested.value = 42", Int(42), true)
	run("table.nested.value", Int(42), true)
	for _, src := range []string{"table.nested.missing", "missing", "x = missing", "x = table.no.nested", "table.nested.value = missing",
		"frozen = x", "delete table.nested.value", "x++", "table.nested.value + x", "x; table.nested.value", "var z=x", "x()", "x = table.nested.value = y", "table.nested.value = 1.25", "table.nested.value = x + 1", "table.nested.__proto__"} {
		run(src, Undefined, false)
	}
	run("x", Int(5), true)
	run("table.nested.value", Int(42), true)
	run("frozen", Int(9), true)
}

func TestEvalAccessGuards(t *testing.T) {
	rt := New()
	vm := rt.vm
	ctx := &evalContext{direct: true}
	const src = "x = y"
	_, err := rt.compileEval(src, String(src), ctx)
	if err != nil {
		t.Fatal(err)
	}
	d := &scopeDesc{names: []string{"x", "y"}, consts: []bool{false, true}, size: 2}
	env := &Env{desc: d, slots: []Value{Int(1), Int(2)}}
	miss := func(name string) {
		t.Helper()
		if _, ok := vm.evalAccess(env, ctx, src); ok || env.slots[0] != Int(1) {
			t.Fatalf("%s had an effect", name)
		}
	}
	env.with = rt.global
	miss("with")
	env.with = nil
	env.vars = map[string]Value{}
	miss("sloppy var")
	env.vars = nil
	d.consts[0] = true
	miss("const")
	d.consts[0] = false
	env.slots[1] = Value{kind: kindEmpty}
	miss("uninitialized")
	env.slots[1] = Int(2)
	vm.reentry = maxGoReentry
	miss("reentry")
	vm.reentry = 0
	rt.callDepth = rt.maxCallDepth
	miss("call depth")
	rt.callDepth = 0
	vm.sp = len(vm.stack)
	miss("stack growth")
	vm.sp = 0
	rt.interruptFlag.Store(flagMemCheck)
	miss("pending memory check")
	rt.interruptFlag.Store(flagInterrupt)
	miss("interrupt")
	rt.interruptFlag.Store(0)
	trigger := rt.mem.trigger
	rt.mem.trigger = rt.mem.alloc + int64(sourceCharge(src)+allocEnv) - 1
	miss("memory pressure")
	rt.mem.trigger = trigger
	ctx.strict = true
	miss("different key")
	ctx.strict = false
	ctx.privateNames = map[string]bool{"foo": true}
	miss("private names")
	ctx.privateNames = nil
	ctx.direct = false
	miss("indirect eval")
	ctx.direct = true
	rt.SetCompileStringsCheck(func() error { return fmt.Errorf("changed") })
	miss("compile policy check")
	rt.SetCompileStringsCheck(nil)
	rt.SetCompileStringsHook(func(*CompileRequest) error { return fmt.Errorf("changed") })
	miss("compile policy hook")
	rt.SetCompileStringsHook(nil)
	rt.mem.inNative = true
	before, alloc := rt.mem.inflight, rt.mem.alloc
	got, ok := vm.evalAccess(env, ctx, src)
	if !ok || got != Int(2) || env.slots[0] != Int(2) ||
		rt.mem.inflight != before+allocEnv || rt.mem.alloc != alloc+int64(sourceCharge(src)+allocEnv) {
		t.Fatal("missing result, write or charge")
	}
}

func TestEvalAccessSemantics(t *testing.T) {
	for name, src := range map[string]string{
		"activation": `function f(o,x){let y;return eval("y = o.x")===o.x && eval("o.x = x")===x&&y!==x&&o.x===x}
            return f({x:4},1)&&f({x:null},2)&&f({x:false},undefined)`,
		"with": `let x=2,o={x:3,[Symbol.unscopables]:{x:true}};
            if(eval('x')!==2)return false;with(o){if(eval('x')!==2)return false;o[Symbol.unscopables].x=false;return eval('x')===3}`,
		"getter": `let x={v:2}, c=2; if(eval("x.v")!==2)return false;
            Object.defineProperty(x,"v",{get(){return ++c}});return eval("x.v")===3 && eval("x.v")===4`,
		"set": `let o={x:0},v=7,c=0;eval('o.x = v');Object.defineProperty(o,'x',{set(x){c+=x}});
            return eval("o.x = v")===7 && c===7`,
		"rhs-effect": `let o={x:0},v=5;eval("o.x = v");
            let prev=o;with({get v(){o={x:100};return 8}}){eval("o.x = v")}return o.x===100 && prev.x===8`,
		"proxy":     `let x={v:5},n=0;eval("x.v");x=new Proxy(x,{get(t,k){n++;return t[k]+1}});return eval("x.v")===6&&n===1`,
		"inherited": `let x={v:2};eval("x.v");delete x.v;Object.setPrototypeOf(x,{v:3});return eval("x.v")===3`,
		"strict": `"use strict";let x={v:0},y=1;eval("x.v = y");Object.freeze(x);y=2;
            try{eval("x.v = y")}catch(e){return e instanceof TypeError&&x.v===1}`,
		"tdz":   `let x=7;if(eval("x")!==7)return false;{try{eval("x")}catch(e){return e instanceof ReferenceError}let x}`,
		"const": `let x=2, y=4;eval("x = y");{const x=9;try{eval("x = y")}catch(e){return e instanceof TypeError&&x===9}}`,
		"array": `let x=[4,5];eval('x[0]');x.shift();return eval('x[0]')===5`,
		"global": `let value=2;globalThis.cacheProbe=5;
            if(eval("cacheProbe")!==5)return false;return eval("cacheProbe = value")===2 && globalThis.cacheProbe===2`,
		"sloppy": `function f(x){eval("var v=x");return eval("v")}return f(1)===1 && f(9)===9`,
		"reentry": `let x={v:1},n=0; eval("x.v");Object.defineProperty(x,"v",{get(){return ++n<4?eval("x.v"):n}});
            return eval("x.v")===4&&n===4`,
		"callee": `function f(x){return eval("x.a")}let seen=0;return f({a:5})===5&&f({get a(){seen++;return 6}})===6&&seen===1`,
	} {
		t.Run(name, func(t *testing.T) {
			v, err := New().RunScript("access.js", "(function(){"+src+"})()")
			if err != nil || v != Bool(true) {
				t.Fatalf("got %v, error %v", v, err)
			}
		})
	}
}
