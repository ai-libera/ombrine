package js

import "testing"

func TestPackedNumbers(t *testing.T) {
	rt := New()
	a := rt.NewArray(Int(1), Int(2), Int(3))
	if !rt.packedNumbers(a) {
		t.Fatal("packed input rejected")
	}
	a.elems[1] = empty
	if rt.packedNumbers(a) {
		t.Fatal("hole accepted")
	}
	a.elems[1] = String("2")
	if rt.packedNumbers(a) {
		t.Fatal("conversion accepted")
	}
	a.elems[1] = Int(2)
	a.alen++
	if rt.packedNumbers(a) {
		t.Fatal("tail hole accepted")
	}
	a.alen--
	rt.Interrupt("pause")
	if rt.packedNumbers(a) {
		t.Fatal("pending interrupt accepted")
	}
	rt.ClearInterrupt()
	rt.callDepth = rt.maxCallDepth
	if rt.packedNumbers(a) {
		t.Fatal("depth limit bypassed")
	}
	rt.callDepth = 0
}

func TestPackedNumberBytes(t *testing.T) {
	v, err := New().RunScript("bytes", `
 (function(){
  const kinds=[Int8Array,Uint8Array,Uint8ClampedArray,Int16Array,Uint16Array,Int32Array,Uint32Array,Float16Array,Float32Array,Float64Array];
  const data=[-0,0,1.5,2.5,-1.25,254.5,255.5,-129,65537,-2147483649,4294967297,2**53,NaN,Infinity,-Infinity,Number.MIN_VALUE,Number.MAX_VALUE];
  const fallback=data.slice();
  fallback[Symbol.iterator]=function*(){for(let i=0;i<this.length;i++)yield this[i]};
  for(const Kind of kinds){
   const got=new Uint8Array(new Kind(data).buffer),want=new Uint8Array(new Kind(fallback).buffer);
   if(got.length!==want.length||got.some((x,i)=>x!==want[i]))throw Error(Kind.name);
  }
  const input=Array.from({length:65537},(_,i)=>i);
  const x=new Float64Array(input);input[65536]=0;
  return x[0]===0&&x[65536]===65536&&x[1024]===1024;
 })()`)
	if err != nil || !v.BoolValue() {
		t.Fatalf("%v %v", v.Export(), err)
	}
}

func TestPackedNumberEffects(t *testing.T) {
	for name, body := range map[string]string{
		"iterator": `
    const a=[1,2],f=Object.getPrototypeOf(a[Symbol.iterator]());
    const next=f.next;let n=0;
    f.next=function(){n++;return next.call(this)};
    const b=new Int16Array(a);
    return n===3&&b[0]===1&&b[1]===2;`,
		"source getter": `
    const a=[1,2,3];
    Object.defineProperty(a,0,{get(){a[2]=9;return 7}});
    return new Uint8Array(a).join()==="7,2,9";`,
		"prototype": `
    const a=[1,,3];
    Object.defineProperty(Array.prototype,1,{configurable:true,get(){return 9}});
    const b=new Uint8Array(a);
    delete Array.prototype[1];
    return b.join()==="1,9,3";`,
		"ordered conversion": `
    const data=[{valueOf(){data[1]=3;return 7}},2];
    const b=new Uint8Array(data);
    return data[1]===3&&b[0]===7&&b[1]===2;`,
		"subclass": `
    class Sub extends Int32Array {}
    const s=new Sub([2,4,8]);return s instanceof Sub&&s.length===3&&s[2]===8;`,
		"bigint": `
    const a=new BigUint64Array([1n,2n]);
    try{new BigUint64Array([1,2]);return false}catch(e){return e instanceof TypeError&&a[1]===2n}`,
		"abrupt": `
    const s=[1,2,3];let seen=0;
    s[Symbol.iterator]=function*(){seen++;yield 8;throw 99};
    try{new Float64Array(s);return false}catch(e){return e===99&&seen===1}`,
	} {
		t.Run(name, func(t *testing.T) {
			v, e := New().RunScript("effects", "(function(){"+body+"})()")
			if e != nil || !v.BoolValue() {
				t.Fatalf("%v %v", v.Export(), e)
			}
		})
	}
}
