package js

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

func TestJoinIntegers(t *testing.T) {
	rt := New()
	vm := rt.vm
	// Repeated hot joins are the only ones worth allocating a table for.
	sep := newFlatString(":")
	for n := 0; n < 32; n++ {
		if vm.joinIntegers(3, sep, 5) != nil || vm.joins != nil {
			t.Fatal("cold join allocated")
		}
	}
	first := vm.joinIntegers(3, sep, 5)
	if first == nil || first.s != "3:5" || first.n != 3 || first.nb != 3 || first.left != nil || !first.ascii {
		t.Fatal("bad flat result")
	}
	before := rt.MemoryUsage()
	if vm.joinIntegers(3, newFlatString(":"), 5) != first || rt.MemoryUsage()-before != 2*allocRope {
		t.Fatal("cache hit or ordinary allocation charge missing")
	}
	// The width can be identical even when the remaining text differs.
	old := vm.joinIntegers(33, newFlatString(":123:"), 9)
	other := vm.joinIntegers(33, newFlatString(":124:"), 9)
	if old == other || other.s != "33:124:9" || old.s != "33:123:9" {
		t.Fatal("hash collision")
	}
	for i := 0; i < 2048; i++ {
		x, y := int32(i*37), int32(12-i)
		d := strings.Repeat("x", i%25)
		s := vm.joinIntegers(float64(x), newFlatString(d), float64(y))
		if s == nil || s.s != fmt.Sprint(x, d, y) {
			t.Fatalf("bad pair %d", i)
		}
	}
	if first.s != "3:5" || old.s != "33:123:9" {
		t.Fatal("replacement mutated an earlier result")
	}
	for _, tc := range []struct {
		a, b      float64
		sep, want string
	}{
		{math.Copysign(0, -1), -12, "\x00\x7f", "0\x00\x7f-12"},
		{-1, math.Copysign(0, -1), "", "-10"},
		{math.MinInt32, math.MaxInt32, strings.Repeat("_", 24), "-2147483648" + strings.Repeat("_", 24) + "2147483647"},
		{math.MinInt32, math.MinInt32, "#", "-2147483648#-2147483648"},
	} {
		if s := vm.joinIntegers(tc.a, newFlatString(tc.sep), tc.b); s == nil || s.s != tc.want || s.n != len(tc.want) {
			t.Fatalf("want %q got %v", tc.want, s)
		}
	}
	for _, n := range []float64{math.Inf(1), math.Inf(-1), math.NaN(), .1, float64(math.MaxInt32) + 1, float64(math.MinInt32) - 1} {
		if vm.joinIntegers(n, sep, 4) != nil || vm.joinIntegers(-1, sep, n) != nil {
			t.Fatal(n)
		}
	}
	for _, d := range []*jsString{newFlatString("à"), newFlatString(strings.Repeat("z", 25)), newFlatString("😀")} {
		if vm.joinIntegers(1, d, 2) != nil {
			t.Fatal("accepted a wide or long separator")
		}
	}
	rt.memLimit = 1 << 30
	rt.mem.trigger = rt.mem.alloc + allocRope
	before = rt.MemoryUsage()
	if vm.joinIntegers(1, sep, 2) != nil || rt.MemoryUsage() != before {
		t.Fatal("guard must precede both additions")
	}
	vm.resetIfIdle()
	if vm.joins != nil || vm.joinWarm != 0 {
		t.Fatal("cache outlived script")
	}
}

func TestJoinNumbersProgram(t *testing.T) {
	rt := New()
	seen := false
	rt.setGlobal("peek", rt.NewFunction("peek", 0, func(rt *Runtime, _ Value, _ []Value) (Value, error) { seen = rt.vm.joins != nil; return Undefined, nil }).Value())
	v, err := rt.RunScript("keys.js", `
 function pair(a,sep,b){return a+sep+b}
 function local(a,b){let j=b;return a+":"+j}
 function imm(a){return a+":"+12}
 function e(a,b){return a+b+3}
 for(let i=0;i<260;i++){
   let x=i-100,y=3-i;
   if(pair(x,"::",y)!==[x,y].join("::")||local(x,y)!==[x,y].join(":")||imm(x)!==[x,12].join(":"))throw i;
 }
 peek();
 let calls="";
 let obj={valueOf(){calls+="n";return 7}};
 let comma={toString(){calls+="s";return ","}};
 let fail={valueOf(){calls+="!";throw 5}};
 try{pair(0,"#",fail)}catch(e){if(e!==5)throw 0}
 try{pair(1,"#",Symbol());throw 0}catch(e){if(!(e instanceof TypeError))throw 0}
 [pair(1,",",obj),pair(1,comma,obj),pair(1,"-",1n),calls,pair(-0,"",-0),pair(5,null,2),pair(1,":"),
 pair(1,":",1.25),pair(1,"🤖",2),pair(1,"\ud800",3).charCodeAt(1),pair(NaN,"/",Infinity),e(3,4)].join("|")
 `)
	if err != nil || v.Export() != "1,7|1,7|1-1|!nsn|00|7|1:undefined|1:1.25|1🤖2|55296|NaN/Infinity|10" || !seen || rt.vm.joins != nil {
		t.Fatalf("got %v, %v, active %v", v.Export(), err, seen)
	}
}
