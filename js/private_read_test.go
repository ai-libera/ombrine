package js

import (
	"strings"
	"testing"
)

func TestFastSymbolIdentity(t *testing.T) {
	a, b := SymbolValue(NewSymbol("same")), SymbolValue(NewSymbol("same"))
	for _, x := range []Value{a, b, String("same"), Int(0), Undefined} {
		got, ok := fastStrictEquals(a, x)
		if !ok || got != strictEquals(a, x) {
			t.Fatalf("comparison with %v returned (%v,%v)", x, got, ok)
		}
	}
	v, err := New().RunScript("symbols", `
		const x=Symbol("token"), y=Symbol("token"), z=Symbol.for("token");
		let trace=[];
		function seen(v){ trace.push(v===x?"x":v===y?"y":"z"); return v }
		function match(k){
			switch(k) {
				case seen(x): return 1;
				case seen(y): return 2;
				case seen(z): return 3;
				case seen(y): return 4;
				default: return 0
			}
		}
		[match(x),match(y),match(Symbol.for("token")),match(Symbol("token")),trace.join("")].join()
	`)
	if err != nil || v.StringValue() != "1,2,3,0,xxyxyzxyzy" {
		t.Fatalf("symbol switch returned %v, %v", v.Export(), err)
	}
}

func TestFastPrivateRead(t *testing.T) {
	rt := New()
	fn, err := rt.RunScript("private", `
		let count=0;
		function make(x){return class {
			#field=x;
			#method(){return this.#field+1}
			get #access() {++count;return this.#method()}
			set #only(v) {}
			read(o) {return o.#field}
			write(o,v) {o.#field=v}
			method(o) {return o.#method()}
			effect(o) {return o.#access}
			fail(o) {return o.#only}
			nested(a) { return b => c => d => this.#field+a+b+c+d }
		}}
		const C=make(3), D=make(3), a=new C(), b=new C(), c=new D();
		for(let i=0;i<100;i++){
			a.write(b,i);
			if(a.read(b)!==i || a.method(b)!==i+1 || a.effect(b)!==i+1) throw Error("changed");
		}
		a.read
	`)
	if err != nil {
		t.Fatal(err)
	}
	if dis := fn.obj().fn.code.disassemble(); !strings.Contains(dis, opInfo[opFEnvPrivate].name) {
		t.Fatal(dis)
	}
	v, err := rt.RunScript("brand", `
		let errors=0;
		const p=new Proxy(a,{get(){throw Error("unexpected trap")}});
		for (const f of [()=>a.read(c),()=>c.read(a),()=>a.read(null),()=>a.read(1),
		                 ()=>a.read(p),()=>a.method({}),()=>a.fail(b),()=>a.effect(c)]) {
			try { f() } catch(e) { if(!(e instanceof TypeError)) throw e; ++errors }
		}
		[errors,count,a.nested(1)(2)(3)(4),a.read(b),c.read(c)].join()
	`)
	if err != nil || v.StringValue() != "8,100,13,99,3" {
		t.Fatalf("private reads returned %v, %v", v.Export(), err)
	}
}
