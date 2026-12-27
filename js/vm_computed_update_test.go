package js

import "testing"

func TestComputedUpdateRead(t *testing.T) {
	rt := New()
	got, err := rt.RunScript("indexed.js", `
    function add(a,k,v){return a[k]+=v}
    function inc(a,k){return a[k]++}
    let a=[5,7],r=[add(a,-0,2),inc(a,1),a.join(":")];
    let b=[1,,3],p=Object.create(Array.prototype,{1:{get(){r.push("get");return 4},set(v){r.push("set"+v)}}});
    Object.setPrototypeOf(b,p);r.push(add(b,1,2));
    let key={toString(){r.push("key");return "0"}};
    r.push(add(a,key,1));
    let proxy=new Proxy(a,{get(t,k){r.push("proxy");return t[k]}});
    r.push(inc(proxy,0));a[1.5]=10;r.push(add(a,1.5,1));
    let t=new Uint8Array([255]);r.push(inc(t,0),t[0]);
    try{add(null,key,1)}catch(e){r.push(e.name)}
    let c=[5];c[0]+=(c.length=0,3);r.push(c[0]);
    r.join()`)
	if err != nil {
		t.Fatal(err)
	}
	if text := rt.ToGoString(got); text != "7,7,7:8,get,set6,6,key,8,proxy,8,11,255,0,TypeError,8" {
		t.Fatal(text)
	}
}

func TestComputedUpdateOperands(t *testing.T) {
	rt := New()
	got, err := rt.RunScript("compound.js", `
    let out=[];
    function patch(a,i,d,y){
      let n=d,m=y;
      a[i]++; a[i]--; a[i]+=n*3; a[i]-=y.f;
      a[i]*=d; a[i]/=2; a[i]+=m.f; return a[i];
    }
    const a=[1],y={f:3};
    for(let i=0;i<80;i++){a[0]=1;patch(a,0,2,y)}
    out.push(a[0]);
    out.push(patch(a,0,2,{get f(){out.push("getter");return 2}}));
    let calls=0;
    function put(x,k,v){x[k]+=v}
    let rhs={valueOf(){calls++;return 5}}; put(a,0,rhs);out.push(a[0],calls);
    const obj={a:5};put(obj,"a",2);out.push(obj.a);
    let z=[1n];put(z,0,3n);out.push(z[0],typeof z[0]);
    const frozen=Object.freeze([3]);
    function strict(x,i){'use strict';x[i]++}
    try{strict(frozen,0)}catch(e){out.push(e.name)}
    let rec=[2];rec[0]+=rec[0];out.push(rec[0]);
    let row=[-0];row[0]*=2;out.push(Object.is(row[0],-0));
    out.join()`)
	if err != nil {
		t.Fatal(err)
	}
	if text := rt.ToGoString(got); text != "7,getter,getter,13,18,1,7,4,bigint,TypeError,4,true" {
		t.Fatal(text)
	}
}
