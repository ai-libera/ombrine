package js

import "testing"

func TestIndexedLocalReads(t *testing.T) {
	for _, tc := range []struct{ name, source, want string }{
		{"own", `
    let rows = [{x:1}, {y:0,x:2}, {x:3}], calls=0;
    function load(k){let i=k; return rows[i].x}
    for(let i=0;i<200;++i) load(i%3);
    let r = [load(-0),load(1)];
    rows[0].x=4; r.push(load(0));
    Object.defineProperty(rows[0],"x",{get(){calls++;return 5}});
    r.push(load(0),calls);
    delete rows[0].x; Object.setPrototypeOf(rows[0],{x:6});r.push(load(0));
    rows[0]=new Proxy({x:7},{get(o,k){calls++;return o[k]}});r.push(load(0),calls);
    r.join()`, "1,2,4,5,1,6,7,2"},
		{"index", `
    let rows = [4,,6], calls=0;
    function load(k){let i=k; return rows[i]}
    let proto=Object.create(Array.prototype,{1:{get(){calls++;return 7}}});
    Object.setPrototypeOf(rows,proto);
    rows["1.5"]=8; rows[-1]=9; rows.NaN=10;rows.Infinity=11; rows[4294967296]=12;
    let r=[load(0),load(1),calls,load("2"),load(1.5),load(-1),load(NaN),load(Infinity),load(4294967296)];
    let k={toString(){++calls;return "2"}}; r.push(load(k),calls);
    rows=new Proxy(rows,{get(o,k){calls++;return o[k]+9}});r.push(load(0),calls);
    rows=new Uint16Array([21]);r.push(load(0));
    rows="xyz";r.push(load(1)); r.join()`, "4,7,1,6,8,9,10,11,12,6,2,13,3,21,y"},
		{"continuation", `
    let rows=[{x:1}], log=[];
    function load(){let i=0; return rows[i].x}
    log.push(load()); rows[0]=null;
    try{load()}catch(e){log.push(e.name)}
    Object.defineProperty(rows,0,{get(){log.push('get');throw 'boom'}});
    try{load()}catch(e){log.push(e)}
    rows=null;try{load()}catch(e){log.push(e.name)}
    log.join()`, "1,TypeError,get,boom,TypeError"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := New()
			got, err := rt.RunScript("read.js", tc.source)
			if err != nil {
				t.Fatal(err)
			}
			if text := rt.ToGoString(got); text != tc.want {
				t.Fatalf("got %q, want %q", text, tc.want)
			}
		})
	}
}
