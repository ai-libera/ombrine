package js

import "testing"

func TestArgumentsShapeIsolation(t *testing.T) {
	for name, src := range map[string]string{
		"aliases":     "function f(a,b){arguments[0]=b+1;b=a+1;return a===4&&arguments[1]===5}return f(1,3)&&f(2,3)",
		"duplicate":   "function f(a,a){a++;return arguments[0]===3&&arguments[1]===7}return f(3,6)",
		"missing":     "function f(a,b){b=5;return arguments.length===1 && !(1 in arguments)}return f(0)",
		"strict":      "function f(a){'use strict';a++;try{arguments.callee}catch(e){return arguments[0]===1&&e instanceof TypeError}}return f(1)",
		"isolation":   "function f(x){return arguments}let a=f(1),b=f(2);Object.defineProperty(a,'length',{get(){throw 1}});delete a.callee;return b.length===1 && b.callee===f && b[0]===2 && [...b].join()==='2'",
		"descriptors": "function f(){return arguments}let a=f(1);return ['length','callee',Symbol.iterator].every(k=>{let d=Object.getOwnPropertyDescriptor(a,k);return d.writable && d.configurable && !d.enumerable})",
		"eval":        "function f(x){let a=eval('arguments');eval('x += 2');return a}let a=f(3),b=f(6);return a[0]===5&&b[0]===8&&a!==b",
	} {
		t.Run(name, func(t *testing.T) {
			v, e := New().RunScript("args.js", "(function(){"+src+"})()")
			if e != nil || v != Bool(true) {
				t.Fatalf("value %v error %v", v, e)
			}
		})
	}
}
