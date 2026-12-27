package js

import "testing"

func TestLocalStringAndLiteralBranches(t *testing.T) {
	v, err := New().RunScript("cases.js", `
	function scan(input) {
		let s = input, count = 0;
		for (let i = 0; i < s.length; i++) {
			const ch = s[i];
			if (ch === "A") count += 2;
			else if (ch === "B") count += 3;
			else count++;
		}
		return count;
	}
	function at(input, index) {
		let s = input, i = index;
		return s[i];
	}
	function large(x) { if (x === 99999999999999999999n) return 1; return 0; }
	let calls = "";
	let target = new Proxy({0:"A", 1:"B", length:2}, {
		get(o, k) { calls += k; return o[k]; }
	});
	let proto = Object.create(Array.prototype);
	let a = ["A",,"B"];
	Object.defineProperty(proto, 1, {get(){ a.length = 1; return "B"; }});
	Object.setPrototypeOf(a, proto);
	let long = "A".repeat(100) + "B".repeat(101);
	Object.defineProperty(String.prototype, "3", {get(){ calls += "x"; return "B"; }});
	[scan("A😃B"), scan(long), scan(target), scan(a),
	 at("ABC", 3), at("ABC", -0), at("ABC", 0.5), at("ABC", NaN),
	 at("ABC", Infinity), at("ABC", 2), at("ABC", 1), calls,
	 large(99999999999999999998n+1n), large(-1n)].join(":")
	`)
	if err != nil || v.Export() != "7:503:5:5:B:A::::C:B:length0length1lengthx:1:0" {
		t.Fatal(v, err)
	}
}
func TestDenseFillTail(t *testing.T) {
	rt := New()
	a := rt.NewArray(make([]Value, 9)...)
	f := &frame{}
	code := []int32{opFLocalLocal, 1, opFLocalGetProp, 0, opGetProp, 0, 0, opFLtJumpF, opJumpIfFalse, 25, opFLocalLocal, 0, opFLocalInt, 1, opInt, 7, opPutElem, opPop, opFIncLocal, 1, opInc, opPutLocal, 1, opJump, 0}
	rt.vm.stack[0], rt.vm.stack[1] = a.Value(), Int(2)
	rt.Interrupt("pause")
	pc := rt.vm.fillTail(f, code, 0, a, 2)
	if pc != 23 || rt.vm.stack[1] != Int(3) || a.elems[2] != Int(7) || a.elems[3] != Undefined {
		t.Fatal("interrupted store", pc)
	}
	rt.ClearInterrupt()
	pc = rt.vm.fillTail(f, code, 0, a, 3)
	if pc != 25 || rt.vm.stack[1] != Int(9) || a.elems[1] != Undefined || a.elems[8] != Int(7) {
		t.Fatal("completion", pc)
	}
	code[12], code[14], code[15] = opFLocalLocal, opGetLocal, 1
	if rt.vm.fillTail(f, code, 0, a, 2) != 0 {
		t.Fatal("induction alias")
	}
}

func TestDenseFillEffects(t *testing.T) {
	v, err := New().RunScript("cases.js", `
	function fill(n,v){
		let a=Array(n),i=0;
		for(;i<a.length;i++)a[i]=v
		return i+":"+a.join()
	}
	function ids(n){
		let a=Array(n)
		for(let i=0;i<a.length;i++)a[i]=i
		return a.join()
	}
	let x=fill(4,"A"),y=ids(4),log="";
	Object.defineProperty(Array.prototype,2,{configurable:true,set(v){this.length=2;log+=v}})
	let z=fill(5,"B")
	delete Array.prototype[2]
	x+";"+y+";"+z+";"+log
	`)
	if err != nil || v.Export() != "4:A,A,A,A;0,1,2,3;3:B,B;B" {
		t.Fatal(v, err)
	}
}
func TestDenseFillOperands(t *testing.T) {
	v, err := New().RunScript("cases.js", `
	function local(n, v) {
		let a = Array(n), i = -0, x = v;
		for (; i < a.length; i++) a[i] = x;
		return a.every(y => Object.is(y, x)) && i === n;
	}
	function self(n) {
		let a = Array(n), i = 0;
		for (; i < a.length; i++) a[i] = a;
		return a.every(x => x === a);
	}
	function constant(n) {
		let a = Array(n);
		for (let i = 0; i < a.length; i++) a[i] = "x";
		return a.join("");
	}
	function locked(a) {
		"use strict";
		let b = a, i = 0;
		try {
			for (; i < b.length; i++) b[i] = 9;
		} catch(e) { return e.name + ":" + i + ":" + a.join(); }
	}
	let a = [0,0,0,0];
	Object.defineProperty(a, 2, {writable: false});
	[local(7, -0), local(3, NaN), self(5), constant(4), locked(a)].join("|")
	`)
	if err != nil || v.Export() != "true|true|true|xxxx|TypeError:2:9,9,0,0" {
		t.Fatal(v, err)
	}
}
