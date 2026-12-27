package js

import "testing"

func TestNumericPowerDispatch(t *testing.T) {
	rt := New()
	v, err := rt.RunScript("power.js", `
function p(x, y) { return x ** y; }
function square(x) { return x ** 2; }
for (const x of [0,-0,NaN,Infinity,-Infinity,-2,1.5,1e-200,1e200]) {
    if (!Object.is(square(x),x*x)) throw "square "+x;
    for (const y of [0,-0,NaN,Infinity,-Infinity,-3,2,0.5,7.5]) {
        if (!Object.is(p(x,y),Math.pow(x,y))) throw "power "+x+" "+y;
    }
}
let log = "";
const lhs = { valueOf(){ log += "x"; return -3; } };
const rhs = { valueOf(){ log += "y"; return 3; } };
if (p(lhs,rhs)!==-27 || log!=="xy") throw "conversion order";
if (p(2n,9n)!==512n) throw "bigint";
try { p(2n, -1n); throw "must throw"; }
catch (e) { if (!(e instanceof RangeError)) throw e; }
try { square(2n); throw "must throw"; }
catch (e) { if (!(e instanceof TypeError)) throw e; }
"ok"`)
	if err != nil || rt.ToGoString(v) != "ok" {
		t.Fatalf("power result %v, error %v", v, err)
	}
}
