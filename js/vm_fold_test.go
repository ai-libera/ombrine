package js

import "testing"

func TestRegisterFoldProgress(t *testing.T) {
	// A flat bytecode walk still sees both assignment boundaries and
	// every original operand. The final store can pair with a reload.
	c := []int32{
		opGetLocal, 0, opGetArg, 0, opMul, opConst, 0, opAdd, opPutLocal, 1,
		opGetLocal, 1, opInt, 2, opDiv, opGetLocal, 2, opSub, opPutLocal, 0,
		opGetLocal, 0, opReturn,
	}
	fuse(c)
	if c[0] != opFLocalFold || c[10] != opFLocalFold || c[18] != opFPutLocalGetLocal {
		t.Fatalf("no chained assignments: %v", c)
	}
	for _, q := range []struct {
		first, second, third Value
		pc                   int
		a, b                 Value
	}{
		{Int(4), Number(.5), Int(1), 20, Number(3.25), Number(8.5)},
		{Int(4), Number(.5), String("1"), 10, Int(2), Number(8.5)},
		{Int(4), String("y"), Int(1), 0, Int(2), Undefined},
		{Undefined, Number(.5), Int(1), 0, Int(2), Undefined},
	} {
		locals := []Value{Int(2), Undefined, q.third}
		pc := foldLocal(c, locals, []Value{q.first}, []Value{q.second})
		if pc != q.pc || !sameValue(locals[0], q.a) || !sameValue(locals[1], q.b) || !sameValue(locals[2], q.third) {
			t.Errorf("wrong continuation: pc %d locals %v for %+v", pc, locals, q)
		}
	}
}

func TestRegisterFoldEffects(t *testing.T) {
	rt := New()
	v, err := rt.RunScript("arithmetic.js", `
    function check(ok){if(!ok)throw Error("unexpected result")}
    function product(a,b) { let x=a; x=x*b-1; return x }
    function scale(a,b) { let x=a; x=x*2/b; return x }
    function chain(a,b) { let x=a, v; x=x*3+1; v=x+b-2; return [x,v] }
    for(let i=0;i<80;i++){
        check(product(i,2)===i*2-1);
        check(chain(i,1)[1]===i*3)
    }
    // Both operations must round. A fused multiply-add would differ.
    check(Object.is(product(1+2**-27,1-2**-27),0));
    check(Object.is(scale(-0,3),-0));
    check(Number.isNaN(scale(0,0)) && scale(1,0)===Infinity);
    check(chain("3","4").join()==="10,102");
    let reads=0;
    let obj={valueOf(){reads++;return 5}};
    check(chain(2,obj).join()==="7,10"&&reads===1);
    check(product(obj,2)===9&&reads===2);
    let boom={valueOf(){reads++;throw 7}};
    try{chain(3,boom);check(false)}catch(e){check(e===7&&reads===3)}
    try{product(1n,2);check(false)}catch(e){check(e instanceof TypeError)}
    function* sequence(a){let x=a;for(let i=0;i<3;i++){x=x*2+1;yield x}}
    check(Array.from(sequence(1)).join()==="3,7,15");
    product`)
	if err != nil {
		t.Fatal(err)
	}
	f := v.obj().fn.code
	found := false
	for p := 0; p < len(f.code); p += 1 + opInfo[f.code[p]].n {
		if f.code[p] == opFLocalFold {
			found = true
		}
	}
	if !found {
		t.Fatalf("arithmetic chain was not selected: %v", f.code)
	}
}

func TestRegisterImmediate(t *testing.T) {
	rt := New()
	v, err := rt.RunScript("add.js", `
    function add(a){let x=a; if (a===null) return null; return x+1}
    let count=0, obj={valueOf(){count++;return 7}};
    function check(ok){if(!ok)throw Error("unexpected result")}
    for(let i=0;i<60;i++)check(add(i)===i+1);
    check(add("a")==="a1" && add(obj)===8 && count===1);
    check(add(null)===null && add(Infinity)===Infinity && Number.isNaN(add(NaN)));
    check(add(9007199254740992)===9007199254740992);
    try{add(2n);check(false)}catch(e){check(e instanceof TypeError)}
    add`)
	if err != nil {
		t.Fatal(err)
	}
	fc := v.obj().fn.code
	for pc := 0; pc+4 < len(fc.code); pc += 1 + opInfo[fc.code[pc]].n {
		if fc.code[pc] == opFLocalInt && fc.code[pc+4] == opAdd {
			return
		}
	}
	t.Fatalf("no numeric local plus integer in %s", fc.disassemble())
}
