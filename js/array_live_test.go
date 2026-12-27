package js

import "testing"

func TestArrayLoopLiveIteration(t *testing.T) {
	rt := New()
	got, err := rt.RunScript("input.js", `
    let log="", seq=[1,2,3], steps=0;
    for (let x of seq) {
      log+=x;
      if(x===1) {seq.push(4);Object.defineProperty(seq,1,{get(){++steps;return 5}})}
      if(x===3) seq.length=3;
    }
    const iterProto=Object.getPrototypeOf([][Symbol.iterator]());
    const next=iterProto.next;
    try {
      for (let x of [6,7,8,9]) {
        log+=x;
        iterProto.next=()=>{throw 0};
        iterProto.return=function(){log+="r"+next.call(this).value;return {done:true}};
        if(x===7)throw "x";
      }
    } catch(e){log+=e}
    finally {iterProto.next=next;delete iterProto.return}
    let custom=[9];
    custom[Symbol.iterator]=function*(){yield "z"};
    for (const x of custom) log+=x;
    let list=[10,20,30], p=Object.create(Array.prototype);
    Object.defineProperty(p,1,{get(){++steps;return 40}});
    for (const x of list) {
      log+=x;
      if(x===10){delete list[1];Object.setPrototypeOf(list,p)}
      if(x===40)break;
    }
    let f=(n)=>{if(!n)throw "done";for(const v of [n]){try{f(v-1)}finally{steps++}}};
    try{f(25)}catch(e){log+=e};
    log+":"+steps`)
	if err != nil || got.Export() != "15367r8xz1040done:27" {
		t.Fatalf("got %v err %v", got.Export(), err)
	}
}

func TestArrayLoopDestructuringEffects(t *testing.T) {
	rt := New()
	got, err := rt.RunScript("input.js", `
   let events="",ip=Object.getPrototypeOf([][Symbol.iterator]());
   let pair=[undefined,1,2], refs=[];
   function init(){pair[1]=7;ip.return=function(){ events+="r"+this.next().value;return {done:true} };return 3}
   let [x=init(),y]=pair;
   delete ip.return;
   let short=[];
   let [a=(short.push(17),3),b=4]=short;
   for (let [u,v] of [[1,2],[3,4],[5,6]]) {
      try {if(u===3)continue;refs.push(()=>u+v)}
      finally {events+=v}
   }
   [events,x,y,a,b,refs[0](),refs[1]()].join()`)
	if err != nil || got.Export() != "r2246,3,7,3,4,3,11" {
		t.Fatalf("got %v err %v", got.Export(), err)
	}
}
