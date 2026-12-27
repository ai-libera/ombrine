package js

import "testing"

func TestBinaryReturnRegisters(t *testing.T) {
	rt := New()
	eval := func(src string) Value { return runProtectorJS(t, rt, src) }
	eval(`
 function wrap(n){
   let x=n;
   function rem(i){return n%i}
   function neg(i){return !(x%i)}
   function rev(i){return i-x}
   function shift(i){return x>>>i}
   function plus(i){return i+n}
   return {rem,neg,rev,plus,shift,set(v){x=v}}
 }
 let a=wrap(7), b=wrap(10)
 for(let i=0;i<80;i++){a.rem(2,5);b.rem(2);a.neg(2);a.rev(2);a.shift(1);a.plus(1)}
 `)
	check := func(f string, want Value, hit bool, args ...Value) {
		t.Helper()
		fd := eval(f).obj().fn
		if n := len(fd.code.code); n < 9 || n > 11 {
			t.Fatalf("unexpected callback shape\n%s", fd.code.disassemble())
		}
		got, ok := binaryReturn(fd, args)
		if ok != hit || ok && !sameValue(got, want) {
			t.Fatalf("got %v hit %v, want %v hit %v\n%s", got, ok, want, hit, fd.code.disassemble())
		}
	}
	check("a.rem", Int(1), true, Int(2), Int(5))
	check("b.rem", Int(0), true, Int(2))
	check("a.rem", Undefined, false)
	check("a.neg", Bool(false), true, Int(2))
	check("a.rev", Int(-5), true, Int(2))
	check("a.shift", Int(3), true, Int(1))
	check("a.plus", Int(9), true, Int(2))
	eval("a.set(-0)")
	check("a.neg", Bool(true), true, Int(2))
	eval("let count=0;a.set({valueOf(){count++;return 5}})")
	check("a.neg", Undefined, false, Int(2))
	if !sameValue(eval("a.neg(2);count"), Int(1)) {
		t.Fatal("conversion replay")
	}
}

func TestBinaryReturnFallback(t *testing.T) {
	runProtectorJS(t, New(), `
 function make(n){
    function add(x){return x+n}
    function rem(x){return n%x}
    function zero(x){return !(n%x)}
    return {add,rem,zero};
 }
 function check(v,w){if(!Object.is(v,w))throw Error(String(v)+" != "+String(w))}
 const a=make(-0);
 check(a.rem(7),-0);check(a.zero(0),true);
 check(make(7).rem(),NaN);check(make('7').add(8),'87');
 check(make(7n).rem(4n),3n);
 let invoked=0;
 function fallback(x=(invoked++,2)){return x+1}
 check(fallback(),3);check(invoked,1);
 function early(){
    function rem(v){return n%v}
    try{return rem(2)}catch(e){return e.name}
    let n=1;
 }
 check(early(),'ReferenceError')
 `)
}

func TestBinaryReturnSharedBody(t *testing.T) {
	p := PrecompileScript("inline.js", `
   function make(k){
    function add(x){return x+k}
    function pair(x,y){return x*y}
    function literal(x){return x+42}
    function fraction(x){return x/.25}
    function def(x=3){return x+k}
    return [add,pair,literal,fraction,def]
   }
   const fs=make(seed);
   for(let i=0;i<30;i++)for(const f of fs)f(1,2);
   fs
 `, PrecompileOptions{})
	for _, seed := range []int{3, 9, -7} {
		rt := New()
		if err := rt.global.Set(rt, "seed", Int(seed)); err != nil {
			t.Fatal(err)
		}
		v, err := rt.RunPrecompiled(p)
		if err != nil {
			t.Fatal(err)
		}
		for i, want := range []Value{Int(seed + 1), Int(2), Int(43), Int(4), Undefined} {
			fd := v.obj().elems[i].obj().fn
			if i == 4 {
				if fd.code.inlineOp != inlineNone {
					t.Fatal("default parameters must execute their prologue")
				}
				continue
			}
			got, ok := binaryReturn(fd, []Value{Int(1), Int(2)})
			if !ok || !sameValue(got, want) {
				t.Fatalf("selector %d returned %v hit %v, want %v\n%s", fd.code.inlineOp, got, ok, want, fd.code.disassemble())
			}
		}
	}
}
