package js

import "testing"

func TestDirectEvalArguments(t *testing.T) {
	for name, src := range map[string]string{
		"empty":        "return eval()===undefined && eval(...[])===undefined",
		"identity":     "let o={};return eval(o,1)===o && eval(...[o,2])===o",
		"extraEffects": "let x=1;return eval('x',x++,++x)===3 && eval('x',++x)===4 && eval(...['x',++x])===5",
		"extraThrow":   "let x=1;try{eval('++x',(()=>{throw 0})())}catch(e){return e===0 && x===1}",
		"retarget":     "let x=0,orig=eval;let v=eval('++x',eval=()=>42);eval=orig;return v===1 && x===1",
		"shadow":       "function run(eval){return eval(1,2,3)===6&&eval(...[2,3,4])===9}return run((...a)=>a[0]+a[1]+a[2])",
		"uncallable":   "let x=0;function run(eval){return eval(1,++x)}try{run(42)}catch(e){return e instanceof TypeError && x===1}",
		"repeated":     "function run(x){return eval('x.a', x.a++)}return run({a:5})===6 && run({a:8})===9",
	} {
		t.Run(name, func(t *testing.T) {
			v, e := New().RunScript("eval-args.js", "(function(){"+src+"})()")
			if e != nil || v != Bool(true) {
				t.Fatalf("value %v error %v", v, e)
			}
		})
	}
}

func TestDirectEvalFirstArgumentPolicy(t *testing.T) {
	rt := New()
	var seen *Object
	calls := 0
	rt.SetCodeLike(func(o *Object) (string, bool) { seen = o; return "x", true })
	rt.SetCompileStringsHook(func(req *CompileRequest) error {
		calls++
		if req.Kind != CompileDirectEval || req.Code != "x" || seen == nil || req.BodyArg != seen.Value() {
			t.Fatalf("bad request %+v", req)
		}
		return nil
	})
	v, e := rt.RunScript("eval-args.js", "(function(){let x=9;return eval({}, {}, ++x)===10 && eval(...[{}, {}, ++x])===11})()")
	if e != nil || v != Bool(true) || calls != 2 {
		t.Fatalf("value %v error %v calls %d", v, e, calls)
	}
}
