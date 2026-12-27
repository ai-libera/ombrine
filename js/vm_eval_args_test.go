package js

import "testing"

func TestDeferredEvalEligibility(t *testing.T) {
	for _, tc := range []struct {
		src      string
		eligible bool
	}{
		{"function(a,s){return eval(s)}", true},
		{"function(a,s){'use strict'; return eval(s)}", true},
		{"function(a,s){return eval(...[s])}", true},
		{"function(a,s){let z;try{z=eval(s)}catch(e){throw e}return z}", true},
		{"function(a,s){return arguments.length+eval(s)}", false},
		{"function(a,s){return eval(s)+(()=>a)()}", false},
		{"function(a=1,s){return eval(s)}", false},
		{"function*(a,s){yield eval(s)}", false},
		{"async function(a,s){return eval(s)}", false},
		{"function(a,s){with({})return eval(s)}", false},
		{"function(arguments,s){return eval(s)}", false},
	} {
		rt := New()
		v, err := rt.RunScript("elig.js", "("+tc.src+")")
		if err != nil {
			t.Fatal(tc.src, err)
		}
		fc := v.obj().fn.code
		if err := rt.ensureCompiled(fc); err != nil {
			t.Fatal(err)
		}
		if got := fc.evalArgSlot != 0; got != tc.eligible {
			t.Errorf("deferred=%t for %s\n%s", got, tc.src, fc.disassemble())
		}
	}
}

func TestDeferredEvalLifecycle(t *testing.T) {
	rt := New()
	var seen []bool
	rt.setGlobal("checkpoint", rt.NewFunction("checkpoint", 0, func(rt *Runtime, _ Value, _ []Value) (Value, error) {
		f := &rt.vm.frames[len(rt.vm.frames)-1]
		if f.code.evalArgSlot == 0 {
			t.Errorf("ineligible %s", f.code.disassemble())
		}
		seen = append(seen, f.argsObj != nil)
		return Undefined, nil
	}).Value())
	v, err := rt.RunScript("lifecycle.js", `
    function f(a,s){a++; let x=eval(s); checkpoint(); return x}
    f(1,"a")===2 && f(2,"a")===3 &&
    f(7,"arguments")[0]===8 && f(9,"arguments")[0]===10 &&
    f(4,"a")===5
 `)
	if err != nil || v != Bool(true) {
		t.Fatal(v, err)
	}
	expected := []bool{true, false, true, true, false}
	if len(seen) != len(expected) {
		t.Fatal(seen)
	}
	for i, x := range expected {
		if seen[i] != x {
			t.Fatalf("materialized %v, want %v", seen, expected)
		}
	}
}

// A full eval is the first point that can observe the implicit
// binding. Preserve strict snapshots, sloppy parameter aliasing and
// reassignment, even if the current scope is a catch or lexical block.
func TestDeferredEvalArguments(t *testing.T) {
	for _, src := range []string{
		`function f(a,s){a++; let x=eval(s); a++; return x}
     f(4,"arguments")[0]===6 && f(5,"arguments")[0]===7`,
		`function f(a,s){"use strict"; a++; let x=eval(s); a++; return x}
     f(4,"arguments")[0]===4 && f(5,"arguments")[0]===5`,
		`function f(a,s){a++;try{throw 1}catch(e){let z=2;eval(s);return a+e+z}}
    f(3,"arguments[0]=10")===13`,
		`function f(a,s){let x=eval(...[s]);a++;return x}
    f(2,"()=>arguments")()[0]===3`,
		`function f(a,a,s){eval(s);return a}
    f(3,4,"arguments[0]=15")===4 && f(3,4,"arguments[1]=15")===15`,
		`function f(a,s){let before=eval(s);eval("arguments=17");return before===a&&eval("arguments")===17}
    f(7,"a")&&f(8,"a")`,
		`function f(a){return eval("arguments")}
    f().length===0 && f(1,2,3)[2]===3`,
		`function f(a,s){let old=eval(s);eval("a=123");return old}
    f(4,"arguments")[0]===123`,
		`function f(a,s){eval("a");eval(s);return eval("arguments[0]")}
    f(1,"a++")===2 && f(2,"a++")===3`,
		`function f(a,s){let x=eval(s);return eval(s)===x}
    f(1,"arguments")&&f(2,"arguments")`,
		`let count=0; function f(a,s){try{eval(s)}catch(e){return eval("arguments[0]")===a&&e===3}}
    let o={get x(){count++;throw 3}}; f(o,"a.x")&&f(o,"a.x")&&count===2`,
		`function f(a,s){return eval(s)}
    let read=f(4,"()=>arguments[0]"); f(9,"a"); read()===4`,
		`function f(a,s){let x=eval(s);return eval("arguments[0]")===a&&x===a}
    f(1,"a")&&f(2,"a")`,
		`function f(a,s){return eval(s)}
    f(6,"arguments.callee")===f`,
		`function f(a,s){let x=eval(s);return typeof x==="function"&&x()===a}
    f(5,"()=>eval('arguments[0]')")`,
	} {
		rt := New()
		v, err := rt.RunScript("args.js", src)
		if err != nil || v != Bool(true) {
			t.Errorf("%s => %v, %v", src, v, err)
		}
	}
}
