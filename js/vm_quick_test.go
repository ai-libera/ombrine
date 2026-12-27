package js

import (
	"math"
	"testing"
)

// Exercise warm closures directly as well as through opCall. Returning the
// right result entirely through the fallback cannot satisfy the hit checks.
func TestQuickReturn(t *testing.T) {
	rt := New()
	run := func(src string) Value {
		t.Helper()
		v, err := rt.RunScript("quick.js", src)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	run(`
        class Rows extends Array {
            get(i,j){return this[i][j]}
            set(i,j,x){this[i][j]=x;return this}
        }
        let rows=new Rows([1,2],new Uint8Array(2));
        let o={xs:[-0,7], at(i){return this.xs[i]}, count(){return this.xs.length}};
        function read(a){return a.xs}
        function key(i,j){return j+"|"+i}
        for(let i=0;i<80;i++){
            rows.set(0,0,i);rows.get(0,0);o.at(1);o.count();read(o);key(1,2);
        }`)
	o, rows := run("o"), run("rows")
	check := func(fn string, this Value, ok bool, want Value, args ...Value) {
		t.Helper()
		fd := run(fn).obj().fn
		if fd.code.inlineOp == inlineNone {
			t.Fatalf("missed selector for %s", fn)
		}
		got, hit := rt.vm.quickResult(fd, this, args, 2+len(args))
		if hit != ok || hit && !sameValue(got, want) {
			t.Fatalf("%s got %v, hit %t", fn, got, hit)
		}
	}
	check("o.count", o, true, Int(2))
	check("o.at", o, true, Number(math.Copysign(0, -1)), Int(0))
	check("o.at", o, false, Undefined, Int(2))
	check("read", Undefined, true, run("o.xs"), o)
	check("read", Undefined, false, Undefined)
	check("rows.get", rows, true, Int(79), Int(0), Int(0))
	check("rows.set", rows, true, rows, Int(1), Int(0), Int(259))
	check("rows.get", rows, true, Int(3), Int(1), Int(0))
	check("rows.set", rows, false, Undefined, Int(1), Int(3), Int(7))
	check("rows.set", rows, false, Undefined, Int(1), Int(0), o)
	check("rows.set", rows, false, Undefined, Int(0), Int(0))
	check("rows.get", rows, false, Undefined, Int(1), String("0"))
	if !sameValue(run("rows[1][0]"), Int(3)) {
		t.Fatal("failed store had an effect")
	}
	run("o.xs=[42]")
	check("o.count", o, true, Int(1))
	check("o.at", o, true, Int(42), Int(0))
	run(`let hits=0;Object.defineProperty(o,"xs",{get(){hits++;return [1,2,3]}});
         Object.defineProperty(rows[0],"0",{get(){hits++;return 13}})`)
	check("o.count", o, false, Undefined)
	check("o.at", o, false, Undefined, Int(0))
	check("read", Undefined, false, Undefined, o)
	check("rows.get", rows, false, Undefined, Int(0), Int(0))
	check("rows.set", rows, false, Undefined, Int(0), Int(0), Int(4))
	if run("hits===0 && o.count()===3 && rows.get(0,0)===13 && hits===2") != Bool(true) {
		t.Fatal("accessor effect")
	}
	fd := run("key").obj().fn
	rt.vm.joinWarm = 32
	if got, ok := rt.vm.quickResult(fd, Undefined, []Value{Int(1), Int(2)}, 4); !ok || got.StringValue() != "2|1" {
		t.Fatal("reordered numeric join")
	}
	if _, ok := rt.vm.quickResult(fd, Undefined, []Value{Int(1), Int(2)}, len(rt.vm.stack)); ok {
		t.Fatal("stack check")
	}
	if _, ok := rt.vm.quickResult(fd, Undefined, []Value{Int(1)}, 3); ok {
		t.Fatal("missing argument")
	}
}

func TestQuickReturnEffects(t *testing.T) {
	rt := New()
	v, err := rt.RunScript("quick-effects.js", `
        function key(x,y){return x+"|"+y}
        function load(x){return x.items}
        function times(x,y){return x*y}
        function check(x){if(!x)throw Error("quick result")}
        for(let i=0;i<128;i++){key(i,i);load({items:i});times(i,1)}
        let trace=[];
        let x={valueOf(){trace.push(1);return 2}},y={valueOf(){trace.push(2);return 3}};
        check(key(x,y)==="2|3" && trace.join("")==="12")
        let p=new Proxy({items:4},{get(o,k){trace.push(3);return o[k]}})
        check(load(p)===4 && trace.join("")==="123")
        let o={items:17}
        try{load({get items(){throw 42}});throw 0}catch(e){check(e===42)}
        check(load(o)===17)
        function run(fn,a,b){return fn(a,b)}
        for(let i=0;i<50;i++){
            check(run(key,1,2)==="1|2");check(run(load,o)===17)
            check(run(times,3,7)===21);check(run(x=>x,11)===11)
        }
        true`)
	if err != nil || v != Bool(true) {
		t.Fatalf("%v %v", v, err)
	}
	rt.SetMaxCallDepth(10)
	v, err = rt.RunScript("quick-depth.js", `
        function recurse(n){return n?recurse(n-1):load(o)}
        let ok=recurse(7)===17
        try{recurse(8);ok=false}catch(e){ok=ok&&e instanceof RangeError}
        ok`)
	if err != nil || v != Bool(true) {
		t.Fatalf("call depth: %v %v", v, err)
	}
}

// A reused frame must initialize every visible slot even when the last
// return left a scalar outside the live stack. Released references must
// never retain the previous invocation's arguments, this or generator.
func TestFrameReuse(t *testing.T) {
	rt := New()
	v, err := rt.RunScript("reuse.js", `
        function check(c){if(!c)throw Error("bad frame")}
        function C(x){this.x=x}
        function seed(a,b,c){let x=c; return a+b+x}
        function read(a,b,c){let local;return a===1&&b===undefined&&c===undefined&&local===undefined&&new.target===undefined}
        function many(a){let x=a;return x}
        function fail(){throw 3}
        function* seq(a){yield a;return 5}
        function run(){
          for(let i=0;i<80;i++){
            check(seed(10,11,12)===33)
            check(read(1))
            check(many(3,{},{},{},{},{},{},{},{},{},{},{})===3)
            let x=new C(i)
            check(seq(x).next().value===x)
            try{fail()}catch(e){check(e===3)}
            check(read(1))
          }
        }
        run();true`)
	if err != nil || v != Bool(true) {
		t.Fatalf("%v %v", v, err)
	}
	vm := rt.vm
	if len(vm.frames) != 0 || vm.sp != 0 || rt.callDepth != 0 {
		t.Fatal("failed to unwind")
	}
	for i, f := range vm.frames[:cap(vm.frames)] {
		if f.code != nil || f.fn != nil || f.env != nil || f.gen != nil || f.argsObj != nil || f.this.ref != nil || f.newTarget != Undefined || f.entry || f.construct {
			t.Fatalf("stale frame %d", i)
		}
	}
}
