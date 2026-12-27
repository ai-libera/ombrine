package js

import "testing"

func TestPackedPush(t *testing.T) {
	rt := New()
	fn, err := rt.RunScript("push.js", "Array.prototype.push")
	if err != nil {
		t.Fatal(err)
	}
	vm := rt.vm
	invoke := func(dst, src *Object, want bool) {
		t.Helper()
		vm.sp = 4
		vm.stack[0], vm.stack[1], vm.stack[2], vm.stack[3] = Int(23), fn, dst.Value(), src.Value()
		before := [4]Value(vm.stack[:4])
		n := dst.alen + src.alen
		ok, err := vm.callPackedSpread(0, 2)
		if ok != want || err != nil {
			t.Fatalf("got %v err %v, want %v", ok, err, want)
		}
		if ok {
			if vm.sp != 2 || vm.stack[0] != Int(23) || vm.stack[1] != Number(float64(n)) || vm.stack[2] != Undefined || vm.stack[3] != Undefined || dst.alen != n {
				t.Fatal("bad result")
			}
		} else if vm.sp != 4 || before != [4]Value(vm.stack[:4]) {
			t.Fatal("miss consumed inputs")
		}
	}
	a := rt.NewArray(Int(3), Int(5))
	invoke(a, a, true)
	if a.elems[2] != Int(3) || a.elems[3] != Int(5) {
		t.Fatal("overlap")
	}
	invoke(a, rt.NewArray(), true)
	holder := rt.newArray(8)
	invoke(holder, a, true)
	invoke(holder, holder, true)
	h, err := rt.arrayCreate(4, nil)
	if err != nil {
		t.Fatal(err)
	}
	invoke(a, h, false)
	invoke(a, rt.NewArray(make([]Value, 33)...), false)
	rt.callDepth = rt.maxCallDepth
	invoke(a, a, false)
	rt.callDepth = 0
	rt.mem.trigger = rt.mem.alloc
	invoke(a, a, false)
	rt.mem.trigger = 1 << 60
	rt.Interrupt("pause")
	invoke(a, a, false)
}

func TestPackedPushEffects(t *testing.T) {
	v, err := New().RunScript("input.js", `
 function add(dst,src) { return dst.push(...src) }
 let out=[], a=[1,2], log="";
 if(add(out,a)!==2 || add(out,out)!==4 || out.join()!=="1,2,1,2") throw 1;
 let b=[1,,3];
 Object.defineProperty(b,1,{get(){log+="g";b[2]=9;return 7}});
 add(out,b);
 a[Symbol.iterator]=function*(){log+="i";yield 42;yield 43};
 add(out,a);
 let p=new Proxy([5],{get(o,k){if(k==="0")log+="p";return o[k]}});add(out,p);
 let dst=[],proto=Object.create(Array.prototype);
 Object.defineProperty(proto,"0",{set(x){log+="s"+x}});
 Object.setPrototypeOf(dst,proto);
 if(add(dst,[9])!==1 || Object.hasOwn(dst,0)) throw 2;
 let other=[];
 other.push=function(...args){log+="f"+args.join();return 88};
 if(add(other,[4,6])!==88) throw 3;
 try{add(Object.freeze([1]),[2]);throw 4}catch(e){if(!(e instanceof TypeError))throw e}
 let values=[];values.push(...[]);values.push(1,2,3);
 Array.prototype.push.call(values,4,5);
 Array.prototype.push.bind(values)(6,7);
 [out.join(),log,values.join()].join(":")`)
	if err != nil || v.Export() != "1,2,1,2,1,7,9,42,43,5:gips9f4,6:1,2,3,4,5,6,7" {
		t.Fatalf("got %v err %v", v.Export(), err)
	}
}

func TestPackedPushDepth(t *testing.T) {
	const source = `
   const push=Array.prototype.push, a=[], b=[1,2,3], bound=push.bind(a);
   function go(n,k){
     if(n>0)return go(n-1,k);
     if(k===0)return a.push(...b);
     if(k===1)return push.call(a,1,2,3);
     if(k===2)return bound(1,2,3);
     return a.push(1,2,3)
   }
   let log="";
   for(let k=0;k<4;k++)for(let n=0;n<16;n++){try{log+=","+go(n,k)}catch(e){if(e.name!=="RangeError")throw e;log+="X"}}
   log`
	run := func(fast bool) string {
		rt := New()
		rt.SetMaxCallDepth(11)
		if !fast {
			a := rt.arrayProto
			a.slots[a.shape.lookup(wkey("push"))].obj().fn.fast = fastNone
		}
		v, err := rt.RunScript("depth.js", source)
		if err != nil {
			t.Fatal(err)
		}
		return v.StringValue()
	}
	if got, want := run(true), run(false); got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}
