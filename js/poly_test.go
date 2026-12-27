package js

import "testing"

func TestPolymorphicFastGuards(t *testing.T) {
	for _, tc := range []struct{ name, script, want string }{
		{"absence", `
    function get(o){return o.foo}
    const proto = {}, mid=Object.create(proto), a=Object.create(mid);
    a.a=1;
    const cases=[{foo:2},{b:1,foo:3},a,{a:1,foo:4},{foo:0}];
    for(let i=0;i<200;++i) get(cases[i%cases.length]);
    const v=[get(a)===undefined];
    proto.foo=5;v.push(get(a));proto.foo=6;v.push(get(a));
    Object.defineProperty(mid,'foo',{get(){return 7},configurable:true});
    v.push(get(a));delete mid.foo;v.push(get(a));delete proto.foo;
    v.push(get(a)===undefined);Object.setPrototypeOf(mid,{foo:8});v.push(get(a));
    Object.setPrototypeOf(a,null);v.push(get(a)===undefined);a.foo=9;v.push(get(a));
    v.join()`, "true,5,6,7,6,true,8,true,9"},
		{"methods", `
    function call(o){return o.f()}
    function method(){return this.n}
    const proto={f:method}, a=Object.create(proto);a.n=7;
    const mix=[{n:1,f:method},{n:2,x:3,f:method},a,{n:4,f:method,z:1}];
    for(let i=0;i<128;++i) call(mix[i%4]);
    const results=[call(a)];a.n=8;results.push(call(a));
    proto.f=function(){return -this.n};results.push(call(a));
    let g=0;Object.defineProperty(proto,'f',{get(){g++;return method}});
    results.push(call(a),g);Object.setPrototypeOf(a,null);
    try{call(a)}catch(e){results.push(e.name)}
    results.join()`, "7,8,-8,8,1,TypeError"},
		{"writes", `
    function put(o,v){'use strict';o.x=v}
    function expr(o,v){'use strict';return o.x=v}
    const a={a:1,b:2,x:0}, b={c:1,x:0}, c={x:2,d:0}, d={x:0};
    const mix=[a,b,c,d];
    for(let i=0;i<80;i++){put(mix[i%4],i);expr(mix[i%4],i+1)}
    const r=[a.x,b.x,c.x,d.x];Object.defineProperty(a,'x',{writable:false});
    try{put(a,3)}catch(e){r.push(e.name)}
    r.push(a.x);let n=0;
    Object.defineProperty(c,'x',{set(v){n+=v}});r.push(expr(c,3));put(c,2);r.push(n);
    Object.freeze(d);try{expr(d,9)}catch(e){r.push(e.name)}
    const p=new Proxy(b,{set(o,k,v){n+=v;return true}});put(p,1);r.push(n);
    delete b.x;Object.preventExtensions(b);try{put(b,5)}catch(e){r.push(e.name)}
    r.join()`, "77,78,79,80,TypeError,77,3,5,TypeError,6,TypeError"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := New()
			got, err := rt.RunScript("poly.js", tc.script)
			if err != nil {
				t.Fatal(err)
			}
			if text := rt.ToGoString(got); text != tc.want {
				t.Fatalf("got %q, want %q", text, tc.want)
			}
		})
	}
}
