package js

import (
	"fmt"
	"testing"
)

const switchGlobalSource = `
function selectCase(x) {
    switch (x) {
    case A: return 1
    case (B): return 2
    case C: return 3
    case D: return 4
    case E: return 5
    case F: return 6
    default: return 0
    case G: return 7
    case H: return 8
    case I:
    case J: return 10
    case K: return 11
    case L: return 12
    }
}
selectCase(A)
selectCase`

func TestGlobalSwitchSharedBody(t *testing.T) {
	p := PrecompileScript("shared.js", switchGlobalSource, PrecompileOptions{})
	for i := 0; i < 4; i++ {
		rt := New()
		// The same names denote fresh identities and different values in
		// each runtime. An alias and signed zeros exercise first-match wins.
		mustRun(t, rt, fmt.Sprintf(`
            const A=Symbol("token"), B={}, C=A, D=-0, E=0, F=NaN,
                G="same", H=void 0, I=null, J=true, K=false, L=%d
        `, i+1))
		v, err := rt.RunPrecompiled(p)
		if err != nil {
			t.Fatal(err)
		}
		fc := v.obj().fn.code
		if len(fc.switches) != 1 || fc.globalCases[fc.switches[0]] == nil {
			t.Fatal("missing global switch index")
		}
		got := mustRun(t, rt, `
            [A,Symbol("token"),B,{},C,D,E,F,"sa"+"me",H,I,J,K,L,1n,7].map(selectCase).join()
        `).Export()
		if got != "1,0,2,0,1,4,4,0,7,8,10,10,11,12,0,0" {
			t.Errorf("runtime %d: %v", i, got)
		}
	}
}

func TestGlobalSwitchFallback(t *testing.T) {
	for _, tc := range []struct{ name, decl, run, want string }{
		{"let", "let L=12", `[selectCase(L),selectCase(L=99),selectCase(12)].join()`, "12,12,0"},
		{"accessor", `var calls=0;Object.defineProperty(globalThis,"L",{get(){ calls++;return 12; }})`, `[calls,selectCase(11),calls,selectCase(12),calls].join()`, "0,11,0,12,1"},
		{"BigInt", "const L=12n", `[selectCase(12),selectCase(12n)].join()`, "0,12"},
		{"TDZ", "", `let r=selectCase(1); try{selectCase(12)}catch(e){r+=","+e.name}; const L=12; r+","+selectCase(12)`, "1,ReferenceError,12"},
		{"unresolvable", "", `let r=selectCase(11);try {selectCase(12)}catch(e){r+=","+e.name};r`, "11,ReferenceError"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := New()
			got := mustRun(t, rt, `const A=1,B=2,C=3,D=4,E=5,F=6,G=7,H=8,I=9,J=10,K=11;`+tc.decl+";"+switchGlobalSource+";"+tc.run).Export()
			if got != tc.want {
				t.Errorf("got %v, want %s", got, tc.want)
			}
		})
	}
}
