package js

import "testing"

func TestTrapKeys(t *testing.T) {
	rt := New()
	vm := rt.vm
	for _, s := range []string{"", "x", "foo", "fao", "\x00bar", "😀", "𝓪", "\xed\xa0\x80", "a long key exceeding thirty two bytes"} {
		v := vm.trapKey(wkey(s))
		if v.kind != KindString || v.str().flat() != s {
			t.Fatalf("key %q became %v", s, v.Export())
		}
		if len(s) > 1 && len(s) <= 32 && vm.trapKey(wkey(s)).str() != v.str() {
			t.Fatalf("no hit for %q", s)
		}
	}
	if vm.trapKey(SymKey(SymIterator)) != symVal(SymIterator) {
		t.Fatal("symbol lost")
	}
	vm.resetIfIdle()
	if vm.trapKeys != nil {
		t.Fatal("retained trap keys across entries")
	}
}

func TestTrapCalls(t *testing.T) {
	for name, body := range map[string]string{
		"closures": `
    let saved=[];const target={quantity:2},sym=Symbol("ref");target[sym]=9;
    const h={
     get(t,k,r){saved.push(arguments);if(this!==h||t!==target||r!==p)throw 1;return t[k]},
     has(t,k){saved.push(arguments);return k in t},
     set(t,k,v,r){saved.push(arguments);t[k]=v;return true},
     getOwnPropertyDescriptor(t,k){saved.push(arguments);return Reflect.getOwnPropertyDescriptor(t,k)},
     defineProperty(t,k,d){saved.push(arguments);return Reflect.defineProperty(t,k,d)},
     deleteProperty(t,k){saved.push(arguments);return Reflect.deleteProperty(t,k)}
    };
    const p=new Proxy(target,h);
    if(p.quantity!==2||p[sym]!==9||!("quantity" in p))return false;
    p.quantity=5;
    const d=Object.getOwnPropertyDescriptor(p,"quantity");
    Object.defineProperty(p,"alias",{value:2,configurable:true});
    delete p.alias;
    return saved.map(x=>x.length).join()==="3,3,2,4,2,3,2"&&saved[0][1]==="quantity"&&saved[1][1]===sym&&saved[3][2]===5&&d.value===5;`,
		"reentry": `
    const p=new Proxy({foo:1,fao:2},{get(t,k,r){if(k==="foo")return r.fao+t[k];return t[k]}});
    return p.foo===3&&p.fao===2&&p.foo===3;`,
		"bound and native": `
    const a=new Proxy({v:6},{get:Reflect.get});
    const b=new Proxy({v:2},{get:(function(t,k){return this.offset+t[k]}).bind({offset:1})});
    return a.v===6&&b.v===3;`,
		"trap freezes target": `
    const p=new Proxy({x:1},{get(t,k){Object.freeze(t);return 2}});
    try{p.x;return false}catch(e){return e instanceof TypeError}`,
		"trap installs setter restriction": `
    const p=new Proxy({},{set(t,k,v){Object.defineProperty(t,k,{get(){return 0}});return true}});
    try{p.a=3;return false}catch(e){return e instanceof TypeError}`,
		"revocation in lookup": `
    const h={get get(){r.revoke();return function(t,k){return t[k]}}};
    const r=Proxy.revocable({key:5},h);
    if(r.proxy.key!==5)return false;
    try{r.proxy.key;return false}catch(e){return e instanceof TypeError}`,
	} {
		t.Run(name, func(t *testing.T) {
			v, e := New().RunScript("trap", "(function(){"+body+"})()")
			if e != nil || !v.BoolValue() {
				t.Fatalf("%v %v", v.Export(), e)
			}
		})
	}
}
