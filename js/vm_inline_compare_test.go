package js

import "testing"

func TestRegisterCompare(t *testing.T) {
	rt := New()
	eval := func(src string) Value { return runProtectorJS(t, rt, src) }
	table := eval(`
 const table={n:3, test(i,j){return i>=0&&j>=0&&i<this.n+1&&j<this.n+1},
   valid(p){return p.row>=0&&p.row<this.n&&p.col>=0&&p.col<this.n},
   outside(i,j){return i<0||j<0||i>this.n-1||j>this.n-1}};
 const p={row:1,col:2};
 for(let i=0;i<80;i++){table.test(1,2);table.valid(p);table.outside(1,2)}
 table
 `)
	check := func(f string, want, hit bool, args ...Value) {
		t.Helper()
		fd := eval("table." + f).obj().fn
		if fd.code.inlineOp != inlineNumericChain {
			t.Fatalf("missing selector %d\n%s", fd.code.inlineOp, fd.code.disassemble())
		}
		got, ok := inlineReturn(fd, table, args)
		if ok != hit || ok && !sameValue(got, Bool(want)) {
			t.Fatalf("got %v hit %v, want %v hit %v\n%s", got, ok, want, hit, fd.code.disassemble())
		}
	}
	check("test", true, true, Int(1), Int(3))
	check("test", false, true, Int(-1))
	check("test", false, false, Int(1))
	check("outside", false, true, Int(1), Int(2))
	check("outside", true, true, Int(3), Int(2))
	check("valid", true, true, eval("p"))
	eval("table.n=1")
	check("valid", false, true, eval("p"))
	eval(`
 let log=[];
 let q=new Proxy({row:0,col:1},{get(t,k){log.push(k);return t[k]}});
 Object.defineProperty(p,'row',{get(){log.push('getter');return -1}});
 Object.defineProperty(p,'col',{get(){throw Error('must skip')}})
 `)
	check("valid", false, false, eval("p"))
	check("valid", false, false, eval("q"))
	if got := eval("table.valid(p);table.valid(q);log.join()").StringValue(); got != "getter,row,row,col,col" {
		t.Fatal(got)
	}
}

func TestRegisterCompareRegression(t *testing.T) {
	runProtectorJS(t, New(), `
 let checks=0;
 function check(v){checks++;if(!v)throw Error(String(checks))}
 function mixed(x,y,z){return x>0&&y<0||z>=1}
 function test(x,y){return x>=0&&x<2&&y>=0&&y<2}
 check(mixed(1,1,1));check(!mixed(0,-1,0));
 check(!test(NaN,1));check(test(-0,1));check(test('1',0));
 check(test(1n,1));check(!test(2n,0));
 let calls=0;
 let o={valueOf(){calls++;return 1}};
 check(test(o,o));check(calls===4)
 `)
}
