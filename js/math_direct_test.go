package js

import "testing"

type mathForwarder struct{ noopHostHooks }

func (mathForwarder) ForwardNative(*Runtime, *Object, []Value) (Value, bool, error) {
	return Number(99), true, nil
}

func TestDirectMathCalls(t *testing.T) {
	rt := New()
	m, err := rt.RunScript("math.js", "Math")
	if err != nil {
		t.Fatal(err)
	}
	host := rt.NewExoticObject(nil, nil, mathForwarder{})
	host.proto = m.obj()
	rt.global.setOwn(wkey("host"), host.Value(), pWritable|pConfigurable)
	v, err := rt.RunScript("direct-math.js", `
const values = [0,-0,NaN,Infinity,-Infinity,-2,2,0.5,-1e-310,1e280];
for (const x of values) for (const y of values) {
  for (const fn of [Math.pow, Math.hypot, Math.atan2]) {
    const expected = Reflect.apply(fn,Math,[x,y]);
    if (!Object.is(fn(x,y),expected)) throw fn.name;
    if (!Object.is(fn.call(null,x,y),expected)) throw "call";
    if (!Object.is(fn.bind(null)(x,y),expected)) throw "bind";
  }
}
for (const args of [[],[3],[3,4],[3,4,12],[3,4,12,-7],[3,4,12,-7,8]]) {
  if (!Object.is(Math.hypot(...args),Reflect.apply(Math.hypot,null,args))) throw "arity";
}
if (Math.hypot(3,4,12)!==13 || Math.hypot(0,0,3,4)!==5) throw "vectors";
if (Math.hypot(Infinity,NaN)!==Infinity) throw "infinity";
if (Math.pow(2,3,1n)!==8 || !Number.isNaN(Math.pow(3))) throw "pow args";
if (host.pow(3,2)!==99 || host.hypot(3,4)!==99 || host.atan2(0,1)!==99) throw "forward";
let log="";
let a={valueOf(){log+="a";return 3}}, b={valueOf(){log+="b";return 4}};
if (Math.pow(a,b)!==81 || Math.hypot(a,b)!==5 || log!=="abab") throw "conversion";
try { Math.hypot(3,4n); throw "must throw" } catch(e) { if(!(e instanceof TypeError)) throw e; }
const saved = Math.pow;
Math.pow = (a,b) => a+b;
if (Math.pow(2,3)!==5 || saved(2,3)!==8) throw "identity";
"ok"`)
	if err != nil || rt.ToGoString(v) != "ok" {
		t.Fatalf("direct math result %v, error %v", v, err)
	}
}

func TestDirectMathRegisters(t *testing.T) {
	rt := New()
	host := rt.NewExoticObject(nil, nil, mathForwarder{})
	if _, ok := directMath(fastMathSqrt, host.Value(), []Value{Int(9)}); ok {
		t.Fatal("handled host receiver")
	}
	if _, ok := directMath(fastFloor, Undefined, []Value{Int(1), host.Value()}); ok {
		t.Fatal("handled surplus argument")
	}
	for id := uint8(fastFloor); id <= fastMathCos; id++ {
		args := []Value{Number(-0.5)}
		if id == fastMathMin || id == fastMathMax {
			args = append(args, Int(0))
		}
		want, hit := rt.vm.fastNativeExec(id, Undefined, args)
		got, ok := directMath(id, Undefined, args)
		if !hit || !ok || !sameValue(got, want) {
			t.Fatalf("math id %d got %v, hit %v, want %v", id, got, ok, want)
		}
	}
	runProtectorJS(t, rt, `
 const values = [0,-0,NaN,Infinity,-Infinity,-2,2,0.5,-0.5,-1e-310,1e280];
 for (const x of values) {
  for (const fn of [Math.sqrt, Math.ceil, Math.floor, Math.abs, Math.sin, Math.cos, Math.round]) {
    const expected = Reflect.apply(fn,Math,[x]);
    if (!Object.is(fn(x),expected)) throw fn.name;
  }
  for(const y of values)for(const fn of [Math.min,Math.max]){
    if(!Object.is(fn(x,y),Reflect.apply(fn,Math,[x,y])))throw fn.name;
  }
 }
 function sq(x) { return Math.pow(x, 2) }
 function sq2(t,x) { let a=x; return t.f(a, 2) }
 const t={f: Math.pow};
 for(let i=0;i<80;i++) {
   let x=values[i%values.length];
   if(!Object.is(sq(x),x*x)||!Object.is(sq2(t,x),x*x))throw "square";
 }
 let n=0,v={valueOf(){n++;return 4}};
 if(sq(v)!==16 || Math.sqrt(v)!==2 || n!==2)throw "conversion";
 t.f = (x,y)=>x+y;
 if(sq2(t,77)!==79) throw "changed";
 Object.defineProperty(t,"f",{get(){n++; return Math.pow}});
 if(sq2(t,3)!==9 || n!==3)throw "getter";
 `)
}
