package js

import "testing"

func TestPackedSpreadCall(t *testing.T) {
	rt := New()
	fn, err := rt.RunScript("callee", `
        function sum(a,b,c){return a+b+c}
        sum(1,2,3);sum
    `)
	if err != nil {
		t.Fatal(err)
	}
	vm := rt.vm
	rt.callDepth = 1
	// Both slices must grow on the successful call. The failed guards
	// must leave the entire input untouched for ordinary spread.
	vm.frames = []frame{{fn: fn.obj(), code: fn.obj().fn.code}}
	vm.stack = []Value{Int(99), fn, Undefined, Int(1), Undefined}
	vm.sp = len(vm.stack)
	reject := func(source *Object) {
		t.Helper()
		vm.stack[4] = source.Value()
		if ok, err := vm.callPackedSpread(1, 2); ok || err != nil ||
			vm.sp != 5 || vm.frames[0].pc != 0 || vm.stack[0] != Int(99) ||
			vm.stack[1] != fn || vm.stack[2] != Undefined ||
			vm.stack[3] != Int(1) || vm.stack[4] != source.Value() {
			t.Fatal("changed the frame on a missed spread")
		}
	}
	reject(rt.NewObject())
	reject(rt.NewArray(make([]Value, 8)...))
	hole := rt.NewArray(Int(2), Int(3))
	hole.elems[0] = empty
	reject(hole)
	a := rt.NewArray(Int(2), Int(3))
	vm.stack[4] = a.Value()
	if ok, err := vm.callPackedSpread(1, 2); !ok || err != nil || len(vm.frames) != 1 ||
		vm.frames[0].pc != 2 || rt.callDepth != 1 || vm.sp != 2 ||
		vm.stack[0] != Int(99) || vm.stack[1] != Int(6) {
		t.Fatalf("packed call failed, handled=%v error=%v", ok, err)
	}
}

func TestPackedSpreadEffects(t *testing.T) {
	_, err := New().RunScript("spread", `
        function same(x,y){if(!Object.is(x,y))throw Error(String(x)+" vs "+String(y))}
        const a=[3,4], error={};
        const obj={id:81,get fn(){a[0]=5;return read}};
        function read(a0,x,y){
          same(this,obj);same(read.caller,outer);
          a[0]=99;a.length=0;
          same(outer.arguments[0],a);same(arguments[2],4);
          return a0+x+y;
        }
        function outer(xs){return obj.fn((xs[0]++,7),...xs)}
        same(outer(a),17);
        function list(){return Array.prototype.join.call(arguments,",")}
        function relay(x,...xs){return list(x,...xs)}
        same(relay(1,2,3),"1,2,3");
        const ap=Array.prototype, orig=ap[Symbol.iterator];
        let calls=0;
        ap[Symbol.iterator]=function*(){++calls;yield 8};
        const changed=relay(1,2,3);ap[Symbol.iterator]=orig;
        same(changed,"1,8");same(calls,1);
        const ip=Object.getPrototypeOf(orig.call([])),next=ip.next;
        ip.next=function(){++calls;return next.call(this)};
        const patched=relay(1,2,3);ip.next=next;
        same(patched,"1,2,3");same(calls,4);
        const xs=[1,,3];
        Object.defineProperty(xs,1,{get(){++calls;xs.length=2;return 34}});
        same(list(9,...xs),"9,1,34");same(calls,5);
        let caught;
        try{(33)(1,...{get [Symbol.iterator](){throw error}})}catch(e){caught=e}
        same(caught,error);
        function fail(){throw error}
        try{fail(...[1,2]);throw 73}catch(e){same(e,error)}
        same(list(1,...[2],...[3]),"1,2,3");
        same(list(...new Uint8Array([5,6])),"5,6");
        same(list(...[1,2,3,4,5,6,7,8,9]),"1,2,3,4,5,6,7,8,9");
        same(Math.max(...[1,2,3]),3);
        same(list(...[]),"");
        function* pause(){return list(1,yield 8,...(yield 9))}
        let it=pause();same(it.next().value,8);same(it.next(2).value,9);
        same(it.next([3,4]).value,"1,2,3,4");
    `)
	if err != nil {
		t.Fatal(err)
	}
}

// Callee resolution may return normally with an interrupt pending. The
// old hidden array's opNewArray polled before even the first argument.
func TestPackedSpreadInterruptBeforeArguments(t *testing.T) {
	rt := New()
	fn, err := rt.RunScript("callee", "let changed=0, items=[2]; function add(a,b){return a+b} add")
	if err != nil {
		t.Fatal(err)
	}
	rt.Global().DefineDataProperty("stop", rt.NewFunction("stop", 0, func(r *Runtime, _ Value, _ []Value) (Value, error) {
		r.Interrupt("pause")
		return fn, nil
	}).Value(), true, false, true)
	for _, src := range []string{"stop()(++changed,...items)", "stop()(...(++changed,items))", "stop()(++changed,...null)"} {
		_, err = rt.RunScript("stop", src)
		if !IsInterrupted(err) {
			t.Fatalf("%s: expected interrupt, got %v", src, err)
		}
		rt.ClearInterrupt()
		out, err := rt.RunScript("resume", "changed")
		if err != nil || out != Int(0) {
			t.Fatalf("%s: argument executed: %v, %v", src, out, err)
		}
	}
}

// Direct eval depends on the resolved callee and on the syntax of the
// reference. Spreading arguments must preserve both, and run every iterator.
func TestPackedSpreadEval(t *testing.T) {
	for name, code := range map[string]string{
		"names": `
			let local = 41;
			return eval(...["local + 1"]) === 42 &&
				eval("local", ...[]) === 41 && eval(...[], ...["local"]) === 41 &&
				eval(...[]) === undefined && (eval)(...["local"]) === 41;`,
		"callee and order": `
			let local = 2, log = "";
			function *tail() {
				log += "a"; local++; yield "local";
				log += "b"; local *= 5; yield "ignored";
			}
			let got = eval(...tail());
			try {
				eval("log += 'unexpected'", ...{[Symbol.iterator]() { throw 74 }});
				return false;
			} catch(e) { if (e !== 74) return false }
			return got === 15 && log === "ab";`,
		"saved reference": `
			let local = 12, saved = eval;
			function *values() { eval = () => -1; yield "local" }
			try { return eval(...values()) === 12 }
			finally { eval = saved }`,
		"indirect": `
			let local = 11;
			return eval?.(...["typeof local"]) === "undefined" &&
				(0,eval)(...["typeof local"]) === "undefined" &&
				({eval}).eval(...["typeof local"]) === "undefined";`,
		"parameters and strict": `
			"use strict";
			function f(x, y = eval(...["x + 1"])) { return y }
			let local = 42;
			return f(7) === 8 && eval("var inner = local", ...[]) === undefined &&
				typeof inner === "undefined";`,
		"shadowed": `
			const scope = {x: 100, eval(a, b) { return this.x + a + b }};
			with (scope) { return eval(1,...[2]) === 103 && eval(1,2) === 103 }`,
		"regular call": `
			function nested(eval) {return eval(...[1,2], 3, ...[4])}
			return nested((...xs) => xs.join("")) === "1234";`,
	} {
		t.Run(name, func(t *testing.T) {
			v, err := New().RunScript("eval-spread", "(function(){\n"+code+"\n})()")
			if err != nil || !v.BoolValue() {
				t.Fatalf("got %v, %v", v.Export(), err)
			}
		})
	}
}
