package js

import "testing"

func TestPropertyPathDepth(t *testing.T) {
	rt := New()
	key := wkey("terminal")
	for _, depth := range []int{4, 5, 6} {
		h := newObjectSlots(rt.emptyShape, nil, 2)
		h.ensureDict()
		p := h
		for i := 1; i < depth; i++ {
			p = newObjectSlots(rt.emptyShape, p, 2)
		}
		fresh := func() *Object { return newObjectSlots(rt.emptyShape, p, 2) }
		a := fresh()
		var read, write propIC
		check := func(want Value) {
			t.Helper()
			got, err := rt.vm.getPropSlow(a, key, &read)
			if err != nil || got != want {
				t.Fatalf("depth %d got %v err %v want %v", depth, got, err, want)
			}
		}
		check(Undefined)
		if (read.poly != nil) != (depth <= maxTransProtos) {
			t.Fatalf("negative depth %d", depth)
		}
		h.addSlot(key, pDefault, Int(4))
		check(Int(4))
		if (read.deep != nil) != (depth <= maxTransProtos) {
			t.Fatalf("positive depth %d", depth)
		}
		if err := rt.vm.putPropSlow(fresh(), key, Int(11), &write, true); err != nil {
			t.Fatal(err)
		}
		if (write.trans != nil) != (depth <= maxTransProtos) {
			t.Fatalf("transition depth %d", depth)
		}
		if putPropTrans(fresh(), &write, Int(12)) != (depth <= maxTransProtos) {
			t.Fatalf("shadow depth %d", depth)
		}
		h.setSlotFlags(0, pConfigurable)
		if putPropTrans(fresh(), &write, Int(13)) {
			t.Fatalf("stale descriptor depth %d", depth)
		}
	}
}

func TestPropertyPathEffects(t *testing.T) {
	_, err := New().RunScript("depth.js", `
(function(){
 "use strict";
 function check(x){if(!x)throw Error('wrong prototype cache result')}
 function chain(p,n){while(n--)p=Object.create(p);return p}
 function get(x){return x.terminal}
 function put(x,v){x.terminal=v}
 for(let depth of [4,5,6]){
  const h=Object.create(null), p=chain(h,depth-1);
  const a=Object.create(p), b=Object.create(p);
  for(let i=0;i<20;i++)check(get(a)===undefined&&get(b)===undefined);
  Object.defineProperty(h,'terminal',{value:4,writable:true,configurable:true});
  for(let i=0;i<20;i++) {
   let q=Object.create(p);
   check(get(a)===4);put(q,i);
   check(get(q)===i && Object.hasOwn(q,'terminal') && get(a)===4);
  }
  Object.defineProperty(h,'terminal',{writable:false});
  let rejected=false;try{put(b,10)}catch(e){rejected=e instanceof TypeError}
  check(rejected&&!Object.hasOwn(b,'terminal')&&get(a)===4);
  let count=0,target=null;
  Object.defineProperty(h,'terminal',{get(){++count;return this===a?7:13},
    set(v){target=this;count+=v},configurable:true});
  for(let i=0;i<12;i++)check(get(a)===7&&get(b)===13);
  put(b,5);check(target===b&&count===29&&!Object.hasOwn(b,'terminal'));
  delete h.terminal;check(get(a)===undefined);
  let alt=Object.create(null);alt.terminal=31;
  Object.setPrototypeOf(h,alt);check(get(a)===31);
  Object.setPrototypeOf(h,null);check(get(a)===undefined);
  let old=Object.getPrototypeOf(p);
  Object.setPrototypeOf(p,new Proxy(old,{get(t,k,r){count++;check(r===a);return 92}}));
  check(get(a)===92&&count===30);
  Object.setPrototypeOf(p,old);check(get(a)===undefined);
 }
})();
`)
	if err != nil {
		t.Fatal(err)
	}
}
