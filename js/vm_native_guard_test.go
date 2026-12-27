package js

import (
	"strings"
	"testing"
)

func TestFastNativeForwarding(t *testing.T) {
	rt := New()
	m, err := rt.RunScript("math.js", "Math")
	if err != nil {
		t.Fatal(err)
	}
	o := rt.NewExoticObject(nil, nil, mathForwarder{})
	o.proto = m.obj()
	rt.global.setOwn(wkey("host"), o.Value(), pWritable|pConfigurable)
	v, err := rt.RunScript("forward.js", `
     const floor=Math.floor, bound=floor.bind(host), call=Function.prototype.call.bind(floor);
     host.floor(1.7)===99 && floor.call(host,1.7)===99 && bound(1.7)===99 &&
       call(host,1.7)===99 && Math.max.call(host,4,8)===99 &&
       host.pow(2,3)===99 && floor(1.7)===1`)
	if err != nil || v != Bool(true) {
		t.Fatalf("native receiver: %v %v", v, err)
	}
	// The receiver of the intrinsic itself can be a host object.
	fn, err := rt.RunScript("f.js", "floor")
	if err != nil || !fn.obj().SetHostHooks(mathForwarder{}) {
		t.Fatal("host callable", err)
	}
	v, err = rt.RunScript("apply.js", `floor.call(null,1.7)===99 && call(null,1.7)===99`)
	if err != nil || v != Bool(true) {
		t.Fatalf("wrapper receiver: %v %v", v, err)
	}
}

func TestFastNativeBudget(t *testing.T) {
	const src = `
   const f=Math.floor, bound=f.bind(null), via=Function.prototype.call.bind(f);
   function walk(n,k){
      if(n>0)return walk(n-1,k);
      if(k===0)return f(1.5);
      if(k===1)return f.call(null,1.5);
      if(k===2)return bound(1.5);
      return via(null,1.5)
   }
   let res="";
   for(let k=0;k<4;k++){
     for(let i=0;i<14;i++){
       try{res+=walk(i,k)}catch(e){if(e.name!=="RangeError")throw e;res+="X"}
     }
     res+="/";
   }
   res`
	run := func(fast bool) string {
		rt := New()
		rt.SetMaxCallDepth(11)
		if !fast {
			v, err := rt.RunScript("setup.js", "Math.floor")
			if err != nil {
				t.Fatal(err)
			}
			v.obj().fn.fast = fastNone
		}
		v, err := rt.RunScript("limit.js", src)
		if err != nil {
			t.Fatal(err)
		}
		return v.StringValue()
	}
	if got, want := run(true), run(false); got != want || !strings.Contains(got, "X") || !strings.Contains(got, "1") {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestHandlerRelease(t *testing.T) {
	rt := New()
	v, err := rt.RunScript("scope.js", `
   function keep(x,n){
     function get(){return x.value}
     try{
       if(n===0)return get();
       if(n===1)throw get();
       get();
     }catch(e){return e+1}
     return 10
   }
   function* suspend(x){function get(){return x};try{yield get()}finally{x=0}}
   const g=suspend(4);
   keep({value:2},0)===2 && keep({value:2},1)===3 && keep({value:5},2)===10 &&
     g.next().value===4 && g.next().done`)
	if err != nil || v != Bool(true) {
		t.Fatalf("handler behavior: %v %v", v, err)
	}
	check := func(h []handler) {
		if len(h) != 0 {
			t.Fatal("handler left active")
		}
		for i, v := range h[:cap(h)] {
			if v.env != nil {
				t.Fatalf("retired handler %d retained an environment", i)
			}
		}
	}
	check(rt.vm.handlers)
	gen, err := rt.RunScript("scope.js", "g")
	if err != nil {
		t.Fatal(err)
	}
	check(gen.obj().internal.(*generator).handlers)
}

func TestFastNativePending(t *testing.T) {
	rt := New()
	floor, err := rt.RunScript("init.js", "Math.floor")
	if err != nil {
		t.Fatal(err)
	}
	vm := rt.vm
	f := frame{}
	copy(vm.stack, []Value{floor, Undefined, Number(1.7)})
	vm.sp = 3
	rt.Interrupt("pause")
	defer rt.ClearInterrupt()
	if hit, e := vm.fastCall(&f, floor.obj().fn.fast, 0, 1); hit || e != nil || vm.sp != 3 || f.pc != 0 || vm.stack[0] != floor || vm.stack[2] != Number(1.7) {
		t.Fatalf("pending call changed state: hit %t err %v pc %d sp %d", hit, e, f.pc, vm.sp)
	}
}
