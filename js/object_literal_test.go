package js

import (
	"strings"
	"testing"
)

func TestPlainLiteralTemplate(t *testing.T) {
	rt := New()
	for src, want := range map[string]bool{
		"({a:1,b:2})": true, "({a:1,a:2})": false, "({a:1,0:2})": false, "({a:1,__proto__:null})": false, "({a:1,get b(){}})": false, "({a:1,['b']:2})": false, "({a:1,...b})": false,
	} {
		sc, err := rt.Compile("literal", src)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(sc.code.disassemble(), "objectlit") != want {
			t.Errorf("%s: %s", src, sc.code.disassemble())
		}
	}
	v, err := rt.RunScript("literal", `
 let i=0;
 function build(){return {a:++i,b:{c:++i,d:()=>i}}}
 let x=build(), y=build();x.b.c=9;
 [x.a,y.a,y.b.c,y.b.d.name,Object.keys(y)].join("|")`)
	if err != nil || v.Export() != "1|3|4|d|a,b" {
		t.Fatalf("%v %v", v, err)
	}
}

func TestLiteralSlotWidths(t *testing.T) {
	rt := New()
	fields := []string{"a:1", "b:2", "c:3", "d:4", "e:5", "f:6", "g:7", "h:8", "i:9"}
	for n := 2; n <= len(fields); n++ {
		src := "(function(){function f(){return {" + strings.Join(fields[:n], ",") + "}} let a=f();a.a=0;return f()})()"
		v, err := rt.RunScript("width", src)
		if err != nil {
			t.Fatal(err)
		}
		o := v.Object()
		if o == nil || len(o.slots) != n {
			t.Fatalf("wrong layout for %d fields", n)
		}
		for i, x := range o.slots {
			if x != Int(i+1) {
				t.Fatalf("width %d slot %d: %v", n, i, x)
			}
		}
	}
}
