package webapi_test

import "testing"

func TestInvalidFrameLocationRealm(t *testing.T) {
	p, _ := newFramePair(t)
	p.Expect(`(function(){
 const w=frames[0];
 try { w.location="http://[bad"; }
 catch(e) { return [e instanceof w.DOMException,e.name].join(); }
 })()`, "true,SyntaxError")
}
