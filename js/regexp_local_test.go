package js

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestLocalMatchSelection(t *testing.T) {
	for _, tc := range []struct {
		body string
		want uint64
	}{
		{"var m; while(m=rx.exec(s)) if(m[0]) break", 1},
		{"let m=rx.exec(s); if(m) return m[1]", 1},
		{"const m=rx.exec(s); return m[0]", 1},
		{"var m,n; m=rx.exec(s);n=rx.exec(s);return m[0]+n[1]", 3},
		{"var m;return m=rx.exec(s)", 0},
		{"var m; if(m=rx.exec(s))return m", 0},
		{"var m=rx.exec(s); return m&&m[0]", 1},
		{"var m=rx.exec(s); return m||m[0]", 0},
		{"var m=rx.exec(s); return m.input", 1},
		{"var m=rx.exec(s); return m.groups", 1},
		{"var m=rx.exec(s); return m.length", 1},
		{"var m=rx.exec(s); return m.unknown", 0},
		{"var m=rx.exec(s);return m.index", 1},
		{"var m=rx.exec(s);return m[s]", 0},
		{"var m=rx.exec(s);return m[-1]", 0},
		{"var m=rx.exec(s);return m[0]()", 0},
		{"var m=rx.exec(s);m[0]='x'", 0},
		{"var m=rx.exec(s);return ()=>m[0]", 0},
		{"var m=rx.exec(s);return eval('m')", 0},
		{"var m=rx.exec(s);return {m}", 0},
		{"var m=rx.exec(s);return [m][0]", 0},
		{"var m=rx.exec(s);if(false)throw m;return m[0]", 0},
		{"var m=rx.exec(s);return m[0]+String(m)", 0},
		{"var m=rx.exec(s);return (x=>x)(m)", 0},
		{"var m=rx.exec(s); if(m[0])return m[0]; return m", 0},
		{"var m=rx.exec(s); return m[0]===s", 1},
	} {
		rt := New()
		v, err := rt.RunScript("select", "(function(rx,s){"+tc.body+"})")
		if err != nil {
			t.Fatal(err)
		}
		fc := v.obj().fn.code
		if err := rt.ensureCompiled(fc); err != nil {
			t.Fatal(err)
		}
		if fc.matchLocals != tc.want {
			t.Errorf("%s: mask %x, want %x\n%s", tc.body, fc.matchLocals, tc.want, fc.disassemble())
		}
	}
}

func TestLocalMatchReuse(t *testing.T) {
	rt := New()
	var seen []*Object
	rt.Global().DefineDataProperty("observe", rt.NewFunction("observe", 0, func(rt *Runtime, _ Value, _ []Value) (Value, error) {
		f := rt.vm.frames[len(rt.vm.frames)-1]
		m := rt.vm.stack[f.lb]
		if m.kind == KindObject {
			seen = append(seen, m.obj())
		}
		return Undefined, nil
	}).Value(), true, false, true)
	v, err := rt.RunScript("reuse", `(function(){
    var m;
    let values=[];
    if(m=/a/.exec("cat")){observe();values.push(m[0],m[1])}
    if(m=/(b)(a)(r)?/.exec("bar")){observe();values.push(m[1],m[2],m[3])}
    if(m=/(x)?y/.exec("y")){observe();values.push(m[0],m[1],m[2])}
    if(m=/no/.exec("yes")) throw Error("not null");
    if(m=/z/.exec("zip")){observe();values.push(m[0],m[1])}
    if(m=/no/.exec("yes")) throw Error("not null");
    return values.join(",")==="a,,b,a,r,y,,,z," && RegExp.lastMatch==="z"
 })()`)
	if err != nil || !v.BoolValue() {
		t.Fatalf("%v %v", v.Export(), err)
	}
	if len(seen) != 4 || seen[0] != seen[1] || seen[0] != seen[2] || seen[0] != seen[3] || seen[0] != rt.rx.spare {
		t.Fatalf("expected one private array, got %p with spare %p", seen, rt.rx.spare)
	}
	if rt.rx.spare.slots[1] != Undefined {
		t.Fatal("retained input on a miss")
	}
	for _, v := range rt.rx.spare.elems[:cap(rt.rx.spare.elems)] {
		if v != Undefined {
			t.Fatal("retained capture on a miss")
		}
	}
}

func TestLocalMatchEffects(t *testing.T) {
	for name, body := range map[string]string{
		"short circuit": `
			function parse(rx,s){
				var m;
				return (m=rx.exec(s)) && [m[0],m.index,m.input,m.length,m.groups];
			}
			const a=parse(/(x)/,"ax"), b=parse(/y/,"ax");
			return a[0]==="x" && a[1]===1 && a[2]==="ax" && a[3]===2 && a[4]===undefined && b===null;`,
		"suspended and recursive": `
     function* run(s){var m; if(m=/(.)/u.exec(s)){yield m[1];yield m[0]} if(m=/b/.exec("b"))yield m[0]}
     function f(s){var m; if(m=/./.exec(s))return f(s.slice(1))+m[0];return ""}
     let x=run("a"),y=run("😀");
     return x.next().value==="a" && y.next().value==="😀" && f("boat")==="taob" &&
       x.next().value==="a" && x.next().value==="b" && y.next().value==="😀";`,
		"saved external": `
     var m;let external=["foreign"];
     if(m=/ab/.exec("cab"))if(m[0]!=="ab")return false;
     m=external;
     if(m=/a/.exec("a"))if(m[0]!=="a")return false;
     return external[0]==="foreign" && external.length===1;`,
		"overrides": `
     var m;let saved, rx=/a/g, original=rx.exec;
     if(m=rx.exec("abc"))if(m[0]!=="a")return false;
     rx.exec=function(){return saved=["changed"]};
     if(m=rx.exec("abc"))if(m[0]!=="changed")return false;
     rx.exec=original; rx.lastIndex=0;
     if(m=rx.exec("aa"))if(m[0]!=="a")return false;
     return saved[0]==="changed" && rx.lastIndex===1;`,
		"prototype invalidation": `
     var m;let saved;
     if(m=/(b)/.exec("abc"))if(m[0]!=="b")return false;
     if(m=/z/.exec("xz")){
        Object.defineProperty(Array.prototype,9,{configurable:true,get(){saved=this;delete Array.prototype[9];return 55}});
        if(m[9]!==55)return false;
     }
     if(m=/b/.exec("bbb"))if(m[0]!=="b")return false;
     if(m=/a/.exec("bbb"))return false;
     return Array.isArray(saved) && saved.length===1 && saved[0]==="z" && saved.index===1 &&
       saved.input==="xz" && saved.groups===undefined && Object.keys(saved).join()==="0,index,input,groups";`,
		"lastIndex": `
     var m;let n=0,rx=/a/y;
     if(m=rx.exec("a"))if(m[0]!=="a")return false;
     rx.lastIndex={valueOf(){n++; return 2}};
     if(m=rx.exec("bba"))if(m[0]!=="a")return false;
     if(n!==1||rx.lastIndex!==3)return false;
     Object.defineProperty(rx,"lastIndex",{writable:false});
     try {m=rx.exec("bbb");return false} catch(e){return e instanceof TypeError && m[0]==="a"}`,
		"other forms": `
     var m;
     if(m=/(?<x>a)/.exec("aa"))if(m[1]!=="a")return false;
     if(m=/(b)/d.exec("b"))if(m[1]!=="b")return false;
     if(m=/(a)(b)(c)(d)/.exec("abcd"))if(m[4]!=="d")return false;
     if(m=/😊/u.exec("😊"))if(m[0]!=="😊")return false;
     if(m=/x/.exec({toString(){return "x"}})) if(m[0]!=="x")return false;
     return RegExp.lastMatch==="x";`,
	} {
		t.Run(name, func(t *testing.T) {
			v, err := New().RunScript("effects", "(function(){"+body+"})()")
			if err != nil || !v.BoolValue() {
				t.Fatalf("%v %v", v.Export(), err)
			}
		})
	}
}

func TestLocalMatchDifferential(t *testing.T) {
	rt := New()
	v, err := rt.RunScript("differential", `
 (function() {
    function one(rx,s,direct){
      var m, values=[];
      if (direct){
        if (m=rx.exec(s)) values.push(m[0],m[1],m[2],m[3],m[4]);
      }else{
        if (m=Reflect.apply(RegExp.prototype.exec,rx,[s])) values.push(m[0],m[1],m[2],m[3],m[4]);
      }
      return values.concat([rx.lastIndex, RegExp.lastMatch, RegExp.$1, RegExp.$2, RegExp.$3]);
    }
    const tests=[/()/y, /(a)(b)?(c)?/g, /a(b)?(z)?/y, /(.)(.)?/gu, /^(\d+)|(🦉)/u, /([a-z])+/i];
    const strings=["", "ab", "abc", "aa", "a\0b", "🦉abc", "É", "\ud800", "19", "123💭", "a".repeat(300)];
    const indexes=[0,-0,1,2,-1,1.8,NaN,Infinity,-Infinity,30,1e15];
    let count=0;
    for(const rx of tests)for(const s of strings)for(const i of indexes){
      /foo(bar)/.exec("foobar");
      rx.lastIndex=i;
      const got=one(rx,s,true);
      /foo(bar)/.exec("foobar");
      rx.lastIndex=i;
      const want=one(rx,s,false);
      if(got.length!==want.length||got.some((x,j)=>!Object.is(x,want[j])))throw Error([rx,s,i,got,want]);
      count++;
    }
    return count
 })()`)
	if err != nil || v != Int(726) {
		t.Fatalf("count=%v err=%v", v.Export(), err)
	}
}

func TestLocalMatchException(t *testing.T) {
	rt := New()
	rt.SetRegExpStepLimit(5000)
	v, err := rt.RunScript("abrupt", `
 (function(){
   var m;
   if(m=/ok/.exec("ok")){
      let rx=/^(a+)+b$/y;
      try {m=rx.exec("a".repeat(28)+"!");return false}
      catch(e){return e instanceof RangeError && m[0]==="ok" && RegExp.lastMatch==="ok" && rx.lastIndex===0}
   }
   return false;
 })()`)
	if err != nil || !v.BoolValue() {
		t.Fatalf("%v %v", v.Export(), err)
	}
	if rt.callDepth != 0 || len(rt.natives) != 0 || rt.mem.inNative {
		t.Fatal("unbalanced native frame")
	}
}

func TestLocalMatchStoreEdges(t *testing.T) {
	for _, code := range [][]int32{
		{opPutLocal, 1},
		{opFPutLocalGetLocal, 1, opGetLocal, 0},
		{opDup, opPutLocal, 1, opJumpIfTrue, 100},
		{opDup, opPutLocal, 1, opJumpIfFalseKeep, 100},
		{opDup, opPutLocal, 1, opJumpIfFalse, 100},
	} {
		width := len(code)
		if code[0] == opFPutLocalGetLocal {
			width = 2
		}
		for n := 0; n < width; n++ {
			if got := matchStore(code[:n]); got != -1 {
				t.Fatalf("truncated %v selected register %d", code[:n], got)
			}
		}
		if got := matchStore(code); got != 1 {
			t.Fatalf("%v: register %d", code, got)
		}
	}
	for _, op := range []int32{opReturn, opJumpIfTrueKeep, opJumpIfNullishCall, opPutLocal} {
		if got := matchStore([]int32{opDup, opPutLocal, 1, op, 5}); got != -1 {
			t.Fatalf("escaping duplicate before %s", opInfo[op].name)
		}
	}
	for _, n := range []int{63, 64, 70} {
		var names []string
		for i := 0; i < n; i++ {
			names = append(names, fmt.Sprintf("a%d", i))
		}
		rt := New()
		got, err := rt.RunScript("mask", "(function(rx,s){var "+strings.Join(names, ",")+",m; if(m=rx.exec(s))return m[0]})")
		if err != nil {
			t.Fatal(err)
		}
		fc := got.obj().fn.code
		if err := rt.ensureCompiled(fc); err != nil {
			t.Fatal(err)
		}
		if fc.matchLocals != uint64(1)<<n {
			t.Fatalf("register %d, mask %x", n, fc.matchLocals)
		}
	}
}

func TestLocalMatchInterrupted(t *testing.T) {
	rt := New()
	rt.Global().DefineDataProperty("pause", rt.NewFunction("pause", 0, func(rt *Runtime, _ Value, _ []Value) (Value, error) {
		rt.Interrupt("pause")
		return String("abc"), nil
	}).Value(), true, false, true)
	_, err := rt.RunScript("interrupt", `
     const rx=/b/y;
     rx.lastIndex=1;
     (function(){ var m; if(m=rx.exec(pause())) return m[0] })()
 `)
	if !IsInterrupted(err) {
		t.Fatalf("expected interruption, got %v", err)
	}
	rt.ClearInterrupt()
	v, err := rt.RunScript("resume", "rx.lastIndex")
	if err != nil || v != Int(1) {
		t.Fatalf("ran matcher after an interrupt: %v %v", v.Export(), err)
	}
}

func TestLocalMatchMemoryBudget(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup string
		limit int64
	}{
		{
			name:  "ascii rope",
			setup: `let s = "a".repeat(1024); for (let i = 0; i < 15; i++) s = s + s;`,
			limit: 4 << 20,
		},
		{
			name:  "non-ascii rope",
			setup: `let s = "é".repeat(512); for (let i = 0; i < 15; i++) s = s + s;`,
			limit: 4 << 20,
		},
		{
			name:  "non-ascii flat",
			setup: `let s = "é".repeat(1 << 20);`,
			limit: 1 << 20,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := New()
			fn, err := rt.RunScript("budget-setup", tc.setup+`
				const rx = /z/;
				function run(rx, x) {
					var m = rx.exec(x);
					return m ? m[0] : "none";
				}
				run;
			`)
			if err != nil {
				t.Fatalf("setup failed: %v", err)
			}
			fc := fn.obj().fn.code
			if err := rt.ensureCompiled(fc); err != nil {
				t.Fatal(err)
			}
			if fc.matchLocals == 0 {
				t.Fatalf("expected run to qualify for matchLocals, got 0\n%s", fc.disassemble())
			}
			rt.SetMemoryLimit(tc.limit)
			v, err := rt.RunScript("budget-exec", `run(rx, s)`)
			var ie *InterruptedError
			if !errors.As(err, &ie) || ie.Reason != oomReason {
				t.Fatalf("expected memory budget error %q, got val=%v err=%v", oomReason, v.Export(), err)
			}
			if rt.callDepth != 0 || len(rt.natives) != 0 || rt.mem.inNative {
				t.Fatalf("unbalanced native frame: callDepth=%d natives=%d inNative=%v", rt.callDepth, len(rt.natives), rt.mem.inNative)
			}
		})
	}
}

func TestLocalMatchLongExecInterrupt(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup string
	}{
		{
			name:  "ascii backtracking",
			setup: `const s = "a".repeat(36) + "!"; const rx = /^(a+)+b$/g;`,
		},
		{
			name:  "non-ascii cached backtracking",
			setup: `const s = "é".repeat(36) + "!"; /z/.exec(s); const rx = /^(é+)+b$/g;`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := New()
			rt.SetRegExpStepLimit(1 << 30)
			fn, err := rt.RunScript("long-setup", tc.setup+`
				function run(rx, x) {
					var m = rx.exec(x);
					return m ? m[0] : "none";
				}
				run;
			`)
			if err != nil {
				t.Fatalf("setup failed: %v", err)
			}
			fc := fn.obj().fn.code
			if err := rt.ensureCompiled(fc); err != nil {
				t.Fatal(err)
			}
			if fc.matchLocals == 0 {
				t.Fatalf("expected run to qualify for matchLocals, got 0\n%s", fc.disassemble())
			}
			timer := time.AfterFunc(15*time.Millisecond, func() { rt.Interrupt("stop") })
			defer timer.Stop()
			_, err = rt.RunScript("long-exec", `run(rx, s)`)
			var ie *InterruptedError
			if !errors.As(err, &ie) || ie.Reason != "stop" {
				t.Fatalf("expected interrupt reason %q, got %v", "stop", err)
			}
			if rt.callDepth != 0 || len(rt.natives) != 0 || rt.mem.inNative {
				t.Fatalf("unbalanced native frame: callDepth=%d natives=%d inNative=%v", rt.callDepth, len(rt.natives), rt.mem.inNative)
			}
			rt.ClearInterrupt()
			li, err := rt.RunScript("check-li", `rx.lastIndex`)
			if err != nil || li != Int(0) {
				t.Fatalf("expected lastIndex 0 after interrupt, got %v err=%v", li.Export(), err)
			}
		})
	}
}

func TestLocalMatchReuseAfterPrepare(t *testing.T) {
	for _, tc := range []struct {
		name string
		src  string
	}{
		{
			name: "ascii rope",
			src:  `const p = "ab" + "x".repeat(5000); const s = p + p + p + p; const rx = /ab/g;`,
		},
		{
			name: "non-ascii rope",
			src:  `const p = "éa" + "x".repeat(5000); const s = p + p + p + p; const rx = /éa/g;`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := New()
			var seen []*Object
			rt.Global().DefineDataProperty("observe", rt.NewFunction("observe", 0, func(rt *Runtime, _ Value, _ []Value) (Value, error) {
				f := rt.vm.frames[len(rt.vm.frames)-1]
				m := rt.vm.stack[f.lb]
				if m.kind == KindObject {
					seen = append(seen, m.obj())
				}
				return Undefined, nil
			}).Value(), true, false, true)
			v, err := rt.RunScript("prepare-reuse", tc.src+`
				(function(){
					var m;
					let n = 0;
					while (m = rx.exec(s)) { observe(); n++; }
					return n;
				})()
			`)
			if err != nil || v != Int(4) {
				t.Fatalf("got %v err=%v", v.Export(), err)
			}
			// Call 1 prepares s via regexpMatch; calls 2..4 reuse one private array.
			if len(seen) != 4 || seen[0] == seen[1] {
				t.Fatalf("expected call 1 fallback and calls 2..4 reuse, len=%d", len(seen))
			}
			for i := 2; i < len(seen); i++ {
				if seen[i] != seen[1] {
					t.Fatalf("call %d allocated a distinct match array", i+1)
				}
			}
		})
	}
}
