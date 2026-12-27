package webapi_test

import (
	"testing"

	"browser/webapi/webapitest"
)

func TestShadowedFormSetter(t *testing.T) {
	e := webapitest.New(t, `<!doctype html><form><input name="method"></form>`, webapitest.Options{})
	defer e.W.Close()
	e.Expect(`(function(){
 "use strict";
 const f=document.querySelector("form"), input=f.firstChild;
 f.method="post";
 if (f.getAttribute("method")!=="post") return "setter skipped";
 if (f.method!==input) return "lost control";
 input.remove();
 return f.method;
 })()`, "post")
}
