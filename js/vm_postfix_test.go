package js

import "testing"

func TestPostfixNumberRegisters(t *testing.T) {
	runProtectorJS(t, New(), `
 "use strict";
 function check(x,y){if(!Object.is(x,y))throw Error(String(x)+" != "+String(y))}
 function save(old,now){return [old,now]}
 function local(a){
    let x=a;
    let [old,now]=save(x++,x);
    check(old,a);check(now,a+1);
    let z=a;
    [old,now]=save(z--,z);
    check(old,a);check(now,a-1)
 }
 function arg(x){
    const orig=x;
    const r=save(x++,x);
    check(r[0],orig);check(r[1],orig+1)
 }
 function capture(x) {
    return function(){return save(x--,x)}
 }
 for(const v of [-0,0,.25,NaN,Infinity,-Infinity,2**53]){
    local(v);arg(v);
    const r=capture(v)();
    check(r[0],v);check(r[1],v-1)
 }
 let num=0;
 function object(){
   let a={valueOf(){num++;return "4"}};
   const r=save(a++,a);
   check(r[0],4);check(r[1],5);
   let b=42n;
   check(b--,42n);check(b,41n);
   const p={get x(){num++;return 6},set x(v){num++;check(v,7)}};
   check(p.x++,6);
   const k=3;
   try{k++;throw Error("const changed")}catch(e){if(!(e instanceof TypeError))throw e}
 }
 object();check(num,3)
 `)
}
