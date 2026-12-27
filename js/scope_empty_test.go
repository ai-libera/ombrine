package js

import "testing"

func TestEmptyDynamicBlocks(t *testing.T) {
	rt := New()
	fn := runProtectorJS(t, rt, `
 function read(x) {
    { try { { return eval("x") } } finally { } }
 }
 if(read(7)!==7)throw "read";
 read
 `).obj().fn.code
	count := 0
	for pc := 0; pc < len(fn.code); pc += 1 + opInfo[fn.code[pc]].n {
		if fn.code[pc] == opPushScope {
			d := fn.descs[fn.code[pc+1]]
			count++
			if !d.isFuncScope || d.size == 0 {
				t.Fatalf("redundant scope\n%s", fn.disassemble())
			}
		}
	}
	if count != 1 {
		t.Fatalf("scope count %d\n%s", count, fn.disassemble())
	}
}

func TestEmptyBlockBoundaries(t *testing.T) {
	p := PrecompileScript("empty.js", `
 function outer(x){
    var y=4, f;
    {
       { eval("var extra=x+1"); }
       { let y=10; { f=()=>eval("x+y+extra") } }
    }
    const a=[];
    for(let i=0;i<3;i++){ {a.push(()=>eval("i"))} }
    let z;
    with({x:20}){ {z=()=>eval("x")} }
    let tdz;
    try{ { let y=eval("y"); } }catch(e){tdz=e instanceof ReferenceError}
    let sum=0;
    for(let i=0;i<4;i++){
       try{ { if(eval("i===1"))continue;if(i===3)break;sum+=i } }
       finally{ sum+=10 }
    }
    return [f(),y,extra,a.map(fn=>fn()).join(""),z(),tdz,sum].join(",")
 }
 outer(3)
 `, PrecompileOptions{})
	for i := 0; i < 3; i++ {
		rt := New()
		v, err := rt.RunPrecompiled(p)
		if err != nil || v.StringValue() != "17,4,4,012,20,true,42" {
			t.Fatalf("got %v, %v", v, err)
		}
	}
}
