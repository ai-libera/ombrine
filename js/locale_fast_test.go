package js

import (
	"strings"
	"testing"
)

func TestFastLocaleCompare(t *testing.T) {
	rt := New()
	run := func(a Value, b ...Value) (Value, bool) { return rt.vm.fastNativeExec(fastStrLocaleCompare, a, b) }
	if _, ok := run(String("a"), String("b")); ok {
		t.Fatal("skipped lazy default initialization")
	}
	if _, err := rt.RunScript("input.js", `"a".localeCompare("b")`); err != nil {
		t.Fatal(err)
	}
	if rt.defaultCollator == nil {
		t.Fatal("no default")
	}
	// Compare against a separately initialized runtime's ordinary collator.
	ref := New()
	c, err := ref.newCollator(Undefined, Undefined)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range []string{"", "!", "A", "a", "aa", "01", "-7", "a\x00b", "a ", "a\x7f", strings.Repeat("x", 64)} {
		for _, b := range []string{"", "A", "a", "2", "01", "!", "Æ", "a\x00a", "a "} {
			x, y := String(a), String(b)
			got, ok := run(x, y)
			if !y.str().ascii {
				if ok {
					t.Fatal("non-ASCII hit")
				}
				continue
			}
			want := ref.collatorCompare(c, a, b)
			if !ok || got.kind != KindNumber || got.num != float64(want) {
				t.Fatalf("%q %q got %v, hit %t, want %d", a, b, got.Export(), ok, want)
			}
		}
	}
	for _, args := range [][]Value{{String("a")}, {String("a"), Int(1)}, {Int(2), String("b")}, {String("ä"), String("a")}, {String("a"), String("b"), String("de")}, {String(strings.Repeat("x", 65)), String("y")}} {
		if _, ok := run(args[0], args[1:]...); ok {
			t.Fatal("unexpected hit")
		}
	}
	rt.callDepth = rt.maxCallDepth
	if _, ok := run(String("a"), String("a")); ok {
		t.Fatal("depth")
	}
	rt.callDepth = 0
	rt.Interrupt("pause")
	if _, ok := run(String("a"), String("a")); ok {
		t.Fatal("pending interrupt")
	}
}

func TestFastLocaleCompareEffects(t *testing.T) {
	rt := New()
	v, err := rt.RunScript("effects.js", `
 let calls=0;
 function cmp(x,y){return x.localeCompare(y)}
 cmp("a","b"); cmp("x","y");
 const a=cmp("x",{toString(){calls++;return "x"}});
 const b="a".localeCompare("A",undefined,{get sensitivity(){calls++;return "base"}});
 const c=String.prototype.localeCompare.call("k","k");
 const d=String.prototype.localeCompare.apply("k",["k"]);
 String.prototype.localeCompare=()=>{calls++;return 17};
 [a,b,c,d,cmp("cat","dog"),calls].join()
 `)
	if err != nil || v.Export() != "0,0,0,0,17,3" {
		t.Fatalf("got %v, error %v", v.Export(), err)
	}
}

func TestFastLocaleCompareDepth(t *testing.T) {
	const source = `
 "a".localeCompare("b");
 const cmp=String.prototype.localeCompare;
 const bound=cmp.bind("a");
 const via=Function.prototype.call.bind(cmp);
 function walk(n,k){
   if(n>0)return walk(n-1,k);
   if(k===0)return "a".localeCompare("b");
   if(k===1)return cmp.call("a","b");
   if(k===2)return bound("b");
   return via("a","b")
 }
 let results="";
 for(let k=0;k<4;k++){
   for(let n=0;n<18;n++){
     try{results+=walk(n,k)}catch(e){if(e.name!=="RangeError")throw e;results+="X"}
   }
   results+="/"
 }
 results`
	run := func(fast bool) string {
		t.Helper()
		rt := New()
		rt.SetMaxCallDepth(14)
		if !fast {
			p := rt.stringProto
			p.slots[p.shape.lookup(wkey("localeCompare"))].obj().fn.fast = fastNone
		}
		v, err := rt.RunScript("depth.js", source)
		if err != nil {
			t.Fatal(err)
		}
		return v.StringValue()
	}
	if got, want := run(true), run(false); got != want || !strings.Contains(got, "X") || !strings.Contains(got, "-1") {
		t.Fatalf("got %q want %q", got, want)
	}
}
