package js

import "testing"

func TestLexicalCallPair(t *testing.T) {
	runProtectorJS(t, New(), `
 "use strict";
 function check(x,y){if(!Object.is(x,y))throw Error(String(x)+" != "+String(y))}
 function wrap(initial){
    let target=initial, count=0;
    function next(){return ++count}
    function invoke(){return target(next())}
    return {invoke,set(v){target=v},count(){return count}}
 }
 function receiver(x){check(this,undefined);return x}
 const a=wrap(receiver), b=wrap(x=>-x);
 for(let i=1;i<=100;i++){check(a.invoke(),i);check(b.invoke(),-i)}
 a.set(x=>x+5);check(a.invoke(),106);
 a.set(null);
 try {a.invoke();throw Error("missing TypeError")}catch(e){if(!(e instanceof TypeError))throw e}
 check(a.count(),102);
 function before(){
    let calls=0;
    function invoke(){return fn(calls++)}
    try{invoke();throw Error("missing ReferenceError")}catch(e){
       if(!(e instanceof ReferenceError))throw e
    }
    const fn=x=>x;
    check(invoke(),0)
 }
 before()
 `)
}

func TestLexicalLocalArgs(t *testing.T) {
	runProtectorJS(t, New(), `
 "use strict";
 function make(initial) {
   let fn=initial;
   function call(i){
     let a=i+1,b=i+3;
     return fn(a,b)
   }
   function repeat(i) {
     let x=i+4;
     return fn(x,x)
   }
   return {call,repeat,set(v){fn=v}}
 }
 let a=make((x,y)=>x-y), b=make((x,y)=>y-x);
 for(let i=0;i<100;i++){
   if(a.call(i)!==-2||a.repeat(i)!==0||b.call(i)!==2)throw "order"
 }
 a.set(function(x,y){if(this!==undefined)throw "receiver"; return x+y});
 if(a.call(10)!==24||a.repeat(10)!==28)throw "replace";
 `)
}
