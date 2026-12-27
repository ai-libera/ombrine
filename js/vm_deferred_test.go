package js

import (
	"slices"
	"testing"
)

func TestDeferredArguments(t *testing.T) {
	rt := New()
	v, err := rt.RunScript("relay.js", `
 function relay(){this.before.apply(this,arguments);return this.after.apply(this,arguments)}
 function mapped(x){return this.after.apply(this,arguments)}
 function mixed(){this.before.apply(this,arguments);return arguments}
 function changed(){arguments=[];return this.after.apply(this,arguments)}
 function shadow(){let read=()=>arguments;return this.after.apply(this,arguments)}
 function named(){return named.handle.apply(this,arguments)}
 function strict(){"use strict";return this.after.apply(this,arguments)}
 function withEval(){eval("");return this.after.apply(this,arguments)}
 ;[relay,mapped,mixed,changed,shadow,named,strict,withEval]
 `)
	if err != nil {
		t.Fatal(err)
	}
	for i, fn := range v.obj().elems {
		f := fn.obj().fn.code
		if e := rt.ensureCompiled(f); e != nil {
			t.Fatal(e)
		}
		var ops []int32
		for pc := 0; pc < len(f.code); pc += opInfo[f.code[pc]].n + 1 {
			ops = append(ops, f.code[pc])
		}
		want := i == 0 || i == 5 || i == 6
		if slices.Contains(ops, opDeferArguments) != want || slices.Contains(ops, opApplyArguments) != want {
			t.Fatalf("defer %s want %t: %v", f.name, want, ops)
		}
	}
}

func TestDeferredArgumentsEffects(t *testing.T) {
	rt := New()
	v, err := rt.RunScript("apply.js", `
 function check(x) { if (!x) throw Error("wrong forwarded call"); }
 function Relay(){this.before.apply(this,arguments); return this.after.apply(this,arguments)}
 function C(){C.init.apply(this,arguments); if(this.run)this.after.apply(this,arguments)}
 function one(){return this.after.apply(this,arguments)}
 let count=0, saved, obj={}, receiver={};
 C.prototype.run=true;
 C.init=function(x,y){this.x=x;this.y=y;this.newTarget=new.target;count++};
 C.prototype.after=function(x,y){
     check(this instanceof C && this.x===x && Object.is(this.y,y) && this.newTarget===undefined);
     check(C.arguments[0]===x && Object.is(C.arguments[1],y));
     count++;
 };
 const c=new C(obj,-0);
 check(count===2&&c.x===obj);
 let seen=[];
 receiver.before=function(x,y){seen.push(this===receiver,arguments.length,x,y);arguments[0]=42};
 receiver.after=function(a,b){return [this===receiver,arguments.length, a, b]};
 let pair=Relay.call(receiver,obj,-0);
 check(pair[0] && pair[1]===2 && pair[2]===obj && Object.is(pair[3],-0) && seen[2]===obj);
 check(Relay.call(receiver)[1]===0);
 check(Relay.apply(receiver,Array(257).fill(3))[1]===257);
 let reads=0;
 receiver.before.apply=function(self,list){
    check(self===receiver&&this===receiver.before&&list.callee===Relay);
    saved=list; list.length=3; delete list[0];
    Object.defineProperty(list,"1",{get(){reads++;return 13}});
 };
 pair=Relay.call(receiver,4,7);
 check(pair[1]===3 && pair[2]===undefined && pair[3]===13 && reads===1);
 receiver.after.apply=function(self,list){check(saved===list);return list.length};
 check(Relay.call(receiver,7,8)===3);
 delete receiver.before.apply;delete receiver.after.apply;
 Object.defineProperty(receiver.before,"apply",{get(){
     receiver.after=function(a){return a+5};
     return Function.prototype.apply;
 },configurable:true});
 check(Relay.call(receiver,3)===8);
 Object.defineProperty(receiver,"after",{get(){throw 17},configurable:true});
 try{Relay.call(receiver,7);throw 0}catch(e){check(e===17)}
 Object.defineProperty(receiver,"after",{value:function bad(){throw 19},configurable:true});
 try{one.call(receiver);throw 0}catch(e){check(e===19)}
 function strict(){"use strict";return this.before.apply(this,arguments)}
 Object.defineProperty(receiver.before,"apply",{value:function(self,list){
     try{list.callee; throw 0}catch(e){check(e instanceof TypeError)}
     return list[0];
 }});
 check(strict.call(receiver,41)===41);
 "passed"
 `)
	if err != nil || v.StringValue() != "passed" {
		t.Fatalf("got %v, %v", v, err)
	}
}
