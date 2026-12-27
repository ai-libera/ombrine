package js

import (
	"strings"
	"testing"
)

func TestPrimitiveStringAppendCache(t *testing.T) {
	rt := New()
	vm := rt.vm
	appendByte := func(prefix string, ch byte) *jsString {
		t.Helper()
		x := vm.appendString(newFlatString(prefix), strCache[ch])
		if x.s != prefix+string(ch) || x.n != len(prefix)+1 || x.nb != x.n || !x.ascii || x.left != nil {
			t.Fatalf("%q + %d yielded %q", prefix, ch, x.s)
		}
		return x
	}
	old := appendByte("abcq", 'x')
	if again := appendByte("abcq", 'x'); again != old {
		t.Fatal("no reuse")
	}
	// Same length, first byte, last byte and appended byte. The full
	// prefix must still be compared, and old results remain immutable.
	if collision := appendByte("aedq", 'x'); collision == old || old.s != "abcqx" {
		t.Fatal("collision mutated or reused a different result")
	}
	for i := 0; i < 128; i++ {
		appendByte("abcq", byte(i))
		appendByte("aedq", byte(i))
		appendByte(strings.Repeat("x", 31), byte(i))
	}
	if old.s != "abcqx" {
		t.Fatal("old result mutated")
	}
	if vm.appends == nil {
		t.Fatal("no cache")
	}
	vm.resetIfIdle()
	if vm.appends != nil {
		t.Fatal("retained across entries")
	}
	hi := newStringFromUnits([]uint16{0xd800})
	lo := newStringFromUnits([]uint16{0xdc00})
	long := newFlatString(strings.Repeat("b", 32))
	rope := concatStrings(newFlatString(strings.Repeat("A", 200)), newFlatString(strings.Repeat("B", 200)))
	for i, pair := range [][2]*jsString{
		{hi, lo}, {lo, hi}, {emptyString, strCache['c']}, {long, strCache['x']}, {rope, strCache['x']},
		{newFlatString("à"), strCache['a']}, {strCache['a'], newFlatString("à")}, {strCache['a'], newFlatString("bc")},
	} {
		a, b := pair[0], pair[1]
		got := vm.appendString(a, b)
		want := concatStrings(a, b)
		if got.n != want.n || got.flat() != want.flat() || vm.appends != nil {
			t.Fatalf("bad fallback %d", i)
		}
	}
}

func TestPrimitiveStringRead(t *testing.T) {
	rt := New()
	_, err := rt.RunScript("primitive.js", `
		"use strict";
		function check(b) { if(!b)throw Error("primitive string mismatch") }
		function get(s,i){return s[i]}
		function size(s){return s.length}
		let touched=0;
		for(let k of ["0","3","-1","1.5","-0","NaN","Infinity","4294967296"])
			Object.defineProperty(String.prototype,k,{configurable:true,get(){touched++;return "inherited"}})
		for(let i=0;i<256;i++){
			const text="abc";
			check(get(text,0)==="a"&&get(text,-0)==="a"&&get(text,2)==="c"&&size(text)===3);
		}
		check(touched===0)
		for(const i of [3,-1,1.5,"-0",NaN,Infinity,4294967296])
			check(get("abc",i)==="inherited");
		check(touched===7 && get("",0)==="inherited" && touched===8)
		check(get("abc",{toString(){touched++;return "1"}})==="b" && touched===9)
		check(get(new String("abc"),0)==="a" && touched===9)
		check(get("\u0000\u007f",1)==="\u007f")
		check(get("é",0)==="é" && get("😀",0)==="\ud83d" && get("😀",1)==="\ude00")
		let joined="\ud83d"+"\ude00";
		check(size(joined)===2 && joined==="😀")
		let rope="x".repeat(300)+"y".repeat(300)
		check(size(rope)===600 && get(rope,300)==="y")
		const p=new Proxy({length:42},{get(t,k){touched++;return t[k]}})
		check(size(p)===42 && touched===10)
		let old,next;
		for(let j=0;j<800;j++){
			let s=j%2 ? "abcq":"aedq"
			next=s+"x";
			check(next===(j%2?"abcqx":"aedqx"))
			if(!j)old=next
		}
		check(old==="aedqx");
	`)
	if err != nil {
		t.Fatal(err)
	}
	if rt.vm.appends != nil {
		t.Fatal("script retained cache")
	}
}
