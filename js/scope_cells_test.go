package js

import "testing"

func TestInlineEnv(t *testing.T) {
	parent := &Env{parent: &Env{}}
	for size := 0; size <= 10; size++ {
		desc := &scopeDesc{size: size, tdz: make([]bool, size)}
		for i := range desc.tdz {
			desc.tdz[i] = i%2 == 0
		}
		a, b := newEnv(desc, parent), newEnv(desc, parent)
		if a == b || a.parent != parent || a.grand != parent.parent || a.desc != desc || len(a.slots) != size || cap(a.slots) != size {
			t.Fatalf("scope of size %d was not initialized correctly", size)
		}
		for i, tdz := range desc.tdz {
			want := Undefined
			if tdz {
				want = empty
			}
			a.slots[i] = Int(i)
			if b.slots[i] != want {
				t.Fatalf("size %d slot %d = %v, want %v", size, i, b.slots[i], want)
			}
		}
	}
}

func TestArgumentsInCapturedScope(t *testing.T) {
	v, e := New().RunScript("captured.js", `
    (function(){
        function make(x){
            let read=()=>arguments[0];
            {
                let x=100;
                if(x!==100) throw Error();
            }
            return {read, update:v=>x=v};
        }
        let a=make(3), b=make(4);
        a.update(9);
        return a.read()===9 && b.read()===4;
    })()`)
	if e != nil || v != Bool(true) {
		t.Fatalf("value %v error %v", v, e)
	}
}
