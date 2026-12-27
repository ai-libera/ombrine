package js

import (
	"math"
	"testing"
)

func TestDenseSearchPrefix(t *testing.T) {
	rt := New()
	obj := rt.NewObject()
	v := obj.Value()
	other := rt.NewObject().Value()
	a := &Object{elems: []Value{other, valNaN, Number(math.Copysign(0, -1)), v, empty, v, valZero}}
	for _, test := range []struct {
		start, limit, step int64
		needle             Value
		index              int64
		found              bool
	}{
		{0, 7, 1, v, 3, true}, {0, 3, 1, v, 3, false}, {4, 7, 1, v, 4, false},
		{6, 7, -1, v, 5, true}, {4, 7, -1, v, 4, false}, {2, 7, -1, v, -1, false},
		{5, 8, 1, other, 7, false}, {7, 8, -1, v, 7, false}, {1, 2, 1, valNaN, 1, false},
		{0, 7, 1, Undefined, 0, false}, {0, 7, 1, valZero, 2, true}, {3, 7, -1, valZero, 2, true},
		{0, 7, 1, Number(1), 4, false}, {6, 7, -1, Number(math.Copysign(0, -1)), 6, true},
	} {
		index, found, err := rt.searchElements(a, test.start, test.limit, test.step, test.needle)
		if err != nil || index != test.index || found != test.found {
			t.Fatalf("%+v => %d, %t, %v", test, index, found, err)
		}
	}
	a.flags |= ofExotic
	if k, found, err := rt.searchElements(a, 0, 7, 1, v); err != nil || k != 0 || found {
		t.Fatal(k, found, err)
	}
}

func TestDenseSearchInterrupt(t *testing.T) {
	rt := New()
	a := &Object{elems: make([]Value, 65537)}
	v := rt.NewObject().Value()
	a.elems[65535] = v
	rt.Interrupt("search poll")
	defer rt.ClearInterrupt()
	// Finding the value skips the poll, even when the flag is set.
	if k, found, err := rt.searchElements(a, 65534, 65537, 1, v); err != nil || k != 65535 || !found {
		t.Fatal(k, found, err)
	}
	for _, x := range []Value{rt.NewObject().Value(), Number(1)} {
		for _, step := range []int64{1, -1} {
			k, found, err := rt.searchElements(a, 65535-step, 65537, step, x)
			if _, ok := err.(*InterruptedError); !ok || found || k != 65535 {
				t.Fatal(step, k, found, err)
			}
		}
	}
	a.elems[65535] = empty
	if k, found, err := rt.searchElements(a, 65534, 65537, 1, v); err != nil || k != 65535 || found {
		t.Fatal(k, found, err)
	}
}

func TestDenseSearchContinuation(t *testing.T) {
	rt := New()
	_, err := rt.RunScript("array-search.js", `
(function(){
 let test=0;
 function check(x){test++;if(!x)throw Error("dense search check "+test)}
 const a={}, b={}, v=[a,NaN,-0,1n,b];
 check(v.includes(NaN)&&v.indexOf(NaN)===-1&&v.lastIndexOf(NaN)===-1);
 check(v.indexOf(0)===2&&v.includes(+0)&&v.lastIndexOf(-0)===2);
 check(!v.includes(1)&&v.indexOf({})===-1&&v.lastIndexOf(b)===4);
 check([,].includes(undefined)&&[,].indexOf(undefined)===-1);
 for(const op of ["includes","indexOf","lastIndexOf"]) {
   const rev=op==="lastIndexOf", end=rev?0:4;
   let t=[a,a,,a,a],hits=0;
   const proto=Object.create(Array.prototype);
   Object.defineProperty(proto,2,{get(){++hits;t[end]=b;return a}});
   Object.setPrototypeOf(t,proto);
   check(t[op](b)===(op==="includes"?true:end)&&hits===1);
   const from={valueOf(){t.length=1;t[0]=b;return rev?4:0}};
   check(t[op](b,from)===(op==="includes"?true:0));
   let grow=[a];
   check(grow[op](b,{valueOf(){grow.push(b);return rev?2:0}})===(op==="includes"?false:-1));
   let order=[];
   const p=new Proxy([a,b,a],{has(o,k){order.push("h"+k);return k in o},get(o,k){order.push("g"+k);return o[k]}});
   check(Array.prototype[op].call(p,b)===(op==="includes"?true:1));
   check(order.join()===(op==="includes"?"glength,g0,g1":rev?"glength,h2,g2,h1,g1":"glength,h0,g0,h1,g1"));
   let threw=false;
   const q=[a,a,a];
   Object.defineProperty(q,1,{get(){throw 42}});
   try{q[op](b)}catch(x){threw=x===42}
   check(threw);
 }
})();
`)
	if err != nil {
		t.Fatal(err)
	}
}
