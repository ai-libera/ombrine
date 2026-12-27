package js

import "testing"

func TestCapturedOwnFieldDispatch(t *testing.T) {
	rt := New()
	v, err := rt.RunScript("capture.js", `
function reader(a) {
  function pair() { return a.x + b.x; }
  try { pair(); throw "must throw"; }
  catch(e) { if (!(e instanceof ReferenceError)) throw e; }
  const b=a;
  return pair;
}
let a={x:1}, f=reader(a);
for (let i=0;i<100;i++) { a.x=i; if (f()!==2*i) throw "field"; }
let count=0;
Object.defineProperty(a,"x",{get(){return ++count},configurable:true});
if (f()!==3 || count!==2) throw "getter";
delete a.x;
Object.setPrototypeOf(a,{x:11});
if (f()!==22) throw "prototype";
const g=reader(new Proxy(a,{get(){return ++count}}));
if (g()!==9 || count!==5) throw "proxy";
"ok"`)
	if err != nil || rt.ToGoString(v) != "ok" {
		t.Fatalf("captured field result %v, error %v", v, err)
	}
}
