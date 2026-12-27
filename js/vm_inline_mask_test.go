package js

import (
	"math"
	"testing"
)

func TestQuickReturnMask(t *testing.T) {
	rt := New()
	eval := func(src string) Value {
		t.Helper()
		v, e := rt.RunScript("mask.js", src)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	eval(`
    function has(bits){return function(){return (this.flags & bits.active)===bits.active}}
    let bits={active:8}, r={flags:9,
        read:has(bits), other:has({active:16}),
        mask(m){return (this.flags & m)==m},
        none(m){return (this.flags & m)===0},
        any(){return (this.flags & 8)!=0},
        off(){return (this.flags & 8)!==8},
        different(a,b){return (this.flags & a)===b},
        change(){return (this.flags & bits.active)===bits.hidden}
    };
    for(let i=0;i<20;i++){
        r.read();r.other();r.mask(1);r.none(2);r.any();r.off();r.different(2,1);r.change()
    }`)
	r := eval("r")
	check := func(name string, want bool, args ...Value) {
		t.Helper()
		fn := eval("r." + name).obj().fn
		if fn.code.inlineOp != inlineMask {
			t.Fatalf("%s missed selector: %v", name, fn.code.code)
		}
		if got, ok := rt.vm.quickResult(fn, r, args, 2+len(args)); !ok || got != Bool(want) {
			t.Fatalf("%s got %v hit %t", name, got, ok)
		}
	}
	check("read", true)
	check("other", false)
	check("mask", true, Int(1))
	check("mask", false, Number(1.75))
	check("mask", false, Number(math.NaN()))
	check("none", true, Number(math.Inf(-1)))
	check("any", true)
	check("off", false)
	eval("bits.active=4;r.flags=4294967295")
	check("mask", true, Int(-1))
	check("mask", false, Number(4294967295))
	check("read", true)
	eval("r.flags=8")
	check("read", false)
	for _, name := range []string{"different", "change"} {
		if eval("r."+name).obj().fn.code.inlineOp == inlineMask {
			t.Errorf("%s matched different operands", name)
		}
	}
	fn := eval("r.mask").obj().fn
	for _, args := range [][]Value{nil, {String("8")}, {r}} {
		if _, ok := rt.vm.quickResult(fn, r, args, 2+len(args)); ok {
			t.Fatal("unexpected argument hit")
		}
	}
	eval(`let calls=0;
 Object.defineProperty(bits,"active",{get(){calls++;return calls===1?8:4}})`)
	fn = eval("r.read").obj().fn
	if _, ok := rt.vm.quickResult(fn, r, nil, 2); ok || eval("calls!==0 || r.read() || calls!==2") != Bool(false) {
		t.Fatal("getter call count or reuse")
	}
	eval(`Object.defineProperty(r,"flags",{get(){calls++;return 8}})`)
	if _, ok := rt.vm.quickResult(fn, r, nil, 2); ok || eval("calls") != Int(2) {
		t.Fatal("receiver accessor")
	}
}

func TestQuickReturnForward(t *testing.T) {
	rt := New()
	v, err := rt.RunScript("relay.js", `
    function relay(){this.before.apply(this,arguments);return this.after.apply(this,arguments)}
    let r={before:function(){},after:function(a){return a.value},relay}, t={value:13};
    let pass=true;
    for(let i=0;i<20;i++)pass=pass&&r.relay(t,1,2)===13;
    if(!pass)throw Error("forward");
    [r,t,r.before,r.after,Function.prototype.apply]`)
	if err != nil {
		t.Fatal(err)
	}
	a := v.obj().elems
	if a[2].obj().fn.code.inlineOp != inlineEmpty || a[3].obj().fn.code.inlineOp != inlineField {
		t.Fatal("unrecognized simple closure")
	}
	{
		vm := rt.vm
		for i, want := range []Value{Undefined, Int(13)} {
			f := frame{base: 2, argc: 3, lb: 5, code: &FuncCode{}}
			copy(vm.stack[2:], []Value{a[1], Int(1), Int(2), a[4], a[2+i], a[0]})
			vm.sp = 8
			hit, e := vm.applyArguments(&f)
			if !hit || e != nil || vm.sp != 6 || f.pc != 4 || vm.stack[5] != want || vm.stack[2] != a[1] || vm.stack[6].ref != nil || vm.stack[7].ref != nil {
				t.Fatalf("forward %d: hit %t err %v pc %d sp %d", i, hit, e, f.pc, vm.sp)
			}
			clear(vm.stack[:8])
			vm.sp = 0
		}
	}
	v, err = rt.RunScript("relay.js", `
    let seen, count=0;
    Object.defineProperty(r.before,'apply',{get(){
        count++;return function(self,args){
            seen=args;
            args[0]={get value(){count++;return 17}};
            return undefined
        }
    }});
    let ok=r.relay(t,1,2)===17 && seen.length===3 && count===2;
    r.after.apply=function(self,args){return seen===args};
    ok && r.relay(t) && count===3`)
	if err != nil || v != Bool(true) {
		t.Fatalf("exposed arguments %v %v", v, err)
	}
}
