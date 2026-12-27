package js

import "testing"

func TestArrayInlineLifetime(t *testing.T) {
	for _, init := range []string{"[]", "[1,2]", "Array(1,2)"} {
		for _, grow := range []string{"a.push(...a,...a)", "a.push(3,4,5,6)", "a[4]=5", "a[8]=9", "a.unshift(3)", "a.splice(0,0,3)", "Object.defineProperty(a,0,{writable:false})"} {
			rt := New()
			v, err := rt.RunScript("init.js", "[].push(0);var a="+init+"; a[0]={i:1}; a[1]={i:2}; a")
			if err != nil {
				t.Fatal(err)
			}
			o := v.obj()
			old := o.elems[:cap(o.elems)]
			if len(old) < 2 || o.flags&(ofInline2|ofInline4) == 0 {
				t.Fatal("missing inline elements", init)
			}
			_, err = rt.RunScript("op.js", grow)
			if err != nil {
				t.Fatal(init, grow, err)
			}
			if o.deadInlineSlots() == 0 {
				t.Fatal(init, grow, "no growth")
			}
			for i, x := range old {
				if x != Undefined {
					t.Fatal(init, grow, i, "abandoned reference")
				}
			}
			v, err = rt.RunScript("check.js", "a.filter(x=>x&&x.i).map(x=>x.i).join('')")
			want := "12"
			if grow == "a.push(...a,...a)" {
				want = "121212"
			}
			if err != nil || v.Export() != want {
				t.Fatal(init, grow, v, err)
			}
		}
	}
}

func TestArrayInlineReservation(t *testing.T) {
	rt := New()
	if n := cap(rt.emptyArrayLiteral().elems); n != 0 {
		t.Fatal("cold allocation", n)
	}
	a := rt.emptyArrayLiteral()
	if _, ok := rt.vm.appendPacked(a, []Value{Int(1)}, 0); !ok {
		t.Fatal("push")
	}
	remaining := rt.arrayReserve
	if remaining == 0 {
		t.Fatal("no sample")
	}
	for range remaining {
		b := rt.emptyArrayLiteral()
		if b.alen != 0 || len(b.elems) != 0 || cap(b.elems) != 4 {
			t.Fatal("reservation")
		}
	}
	if n := cap(rt.emptyArrayLiteral().elems); n != 0 {
		t.Fatal("unbounded allocation", n)
	}
}
