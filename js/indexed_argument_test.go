package js

import "testing"

func TestIndexedArgumentReads(t *testing.T) {
	rt := New()
	got, err := rt.RunScript("arg.js", `
    function load(a,k,d){
      let i=k,off=d;
      return [a[i],a[i+1],a[i-1],a[i+off],a[i-off]].join()
    }
    const out=[];
    const row=[10,20,30,40,50];
    out.push(load(row,2,2),load(new Float64Array(row),2,2));
    out.push(load(new Uint8Array(row),-0,1));
    out.push(load("abcde",2,2));
    let calls=0;
    Object.defineProperty(row,3,{get(){++calls;return 41}});
    let offset={valueOf(){++calls;return 1}};
    out.push(load(row,2,offset),calls);
    const p=new Proxy(row,{get(t,k){calls++;return t[k]}});
    out.push(load(p,2,2),calls);
    row[1.5]=17;out.push(load(row,1.5,0.5));
    const args = {get 2(){throw 'bad'}};
    try{load(args,2,1)}catch(e){out.push(e)}
    out.join('|')`)
	if err != nil {
		t.Fatal(err)
	}
	if text := rt.ToGoString(got); text != "30,40,20,50,10|30,40,20,50,10|10,20,,20,|c,d,b,e,a|30,41,20,41,20|4|30,41,20,50,10|10|17,,,30,20|bad" {
		t.Fatal(text)
	}
}
