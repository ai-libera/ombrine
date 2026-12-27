package js

import "testing"

func TestConcatFastArrays(t *testing.T) {
	rt := New()
	x := rt.NewArray(Int(1), empty, Int(3))
	y := rt.NewArray(empty, Int(2))
	a, err := rt.concatDense(x, []Value{y.Value(), x.Value()})
	if err != nil || a == nil || a.alen != 8 || cap(a.elems) != 8 || a.elems[1] != empty || a.elems[3] != empty || a.elems[6] != empty {
		t.Fatalf("unexpected result %p %v", a, err)
	}
	x.elems[0] = Int(9)
	y.elems[1] = Int(8)
	if a.elems[0] != Int(1) || a.elems[4] != Int(2) || a.elems[5] != Int(1) {
		t.Fatal("aliased source")
	}
	huge := rt.newArrayFromSlice(make([]Value, 65536))
	for _, input := range [][]Value{{Int(1)}, {huge.Value()}, make([]Value, 33)} {
		if a, err := rt.concatDense(x, input); a != nil || err != nil {
			t.Fatal("fallback skipped")
		}
	}
	rt.Interrupt("pause")
	if a, _ := rt.concatDense(x, nil); a != nil {
		t.Fatal("pending interrupt skipped")
	}
}

func TestConcatFastEffects(t *testing.T) {
	for name, body := range map[string]string{
		"species": `
     let called=0; const a=[1,2],b=[3];
     a.constructor={[Symbol.species]:function(n){called++;b[0]=4;return []}};
     return a.concat(b).join()==="1,2,4"&&called===1;`,
		"spread": `
     let a=[1],b=[2]; b[Symbol.isConcatSpreadable]=false;
     const c=a.concat(b);return c.length===2&&c[1]===b;`,
		"inherited spread": `
     let events=0;
     Object.defineProperty(Object.prototype,Symbol.isConcatSpreadable,{get(){events++;return true}});
     return [1].concat([2]).join()==="1,2"&&events===2;`,
		"inherited index": `
     let n=0;
     Object.defineProperty(Array.prototype,1,{configurable:true,get(){n++;return 8}});
     let a=[1,,2].concat([3,,4]);
     delete Array.prototype[1];
     return n===2&&a.join()==="1,8,2,3,8,4";`,
		"holes": `
     let x=[,undefined],y=[1,,3],z=x.concat(y,x);
     return z.length===7&&!(0 in z)&&1 in z&&!(3 in z)&&!(5 in z)&&6 in z;`,
		"getter": `
     let x=[1,2],y=[3];
     Object.defineProperty(x,1,{get(){y[0]=9;return 7}});
     return x.concat(y).join()==="1,7,9";`,
		"override": `
     let x=[1],p=new Proxy([3],{get(t,k){return k==="0"?5:t[k]}});
     return x.concat(p).join()==="1,5";`,
	} {
		t.Run(name, func(t *testing.T) {
			v, e := New().RunScript("concat", "(function(){"+body+"})()")
			if e != nil || !v.BoolValue() {
				t.Fatalf("%v %v", v.Export(), e)
			}
		})
	}
}
