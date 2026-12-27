package js

import "testing"

func TestPrototypeShapeIdentity(t *testing.T) {
	rt := New()
	v, err := rt.RunScript("shapes", `
 let p={x:1},q={x:2};
 function make(p){let a=Object.create(p);a.y=3;return a}
 let a=make(p),b=make(q),c=make(p);
 function read(o){return o.x}
 for(let i=0;i<100;i++){if(read(a)+read(b)!==3)throw 1}
 Object.setPrototypeOf(c,q); q.x=9;
 if(read(c)!==9||read(a)!==1)throw 2;
 [a,b,make(p)]`)
	if err != nil {
		t.Fatal(err)
	}
	e := v.obj().elems
	if e[0].obj().shape == e[1].obj().shape || e[0].obj().shape != e[2].obj().shape {
		t.Fatal("wrong shape sharing across prototypes")
	}
}

func TestConstructorShapeRoot(t *testing.T) {
	rt := New()
	v, err := rt.RunScript("ctor", `function C(){this.k=1} new C()`)
	if err != nil {
		t.Fatal(err)
	}
	o := v.obj()
	root := o.shape.parent
	if root == nil || root.branches == nil || root.branches.proto.Value() != o.proto {
		t.Fatal("constructor shape lost its prototype")
	}
}
