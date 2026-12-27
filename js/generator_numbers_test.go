package js

import (
	"fmt"
	"slices"
	"testing"
)

func TestGeneratorNumericStep(t *testing.T) {
	for _, tc := range []struct {
		body string
		want Value
	}{
		{"let i=0; for(;i<4;i++){yield i}", Int(1)},
		{"let i=4; while(i>0){yield i; i--}", Int(3)},
		{"let a=1;yield a; a+=step;yield a+2", Int(6)},
		{"let a=8;yield a; a-=step;yield a<=5", Bool(true)},
		{"let a=1;yield a; a*=step;yield a", Int(3)},
		{"let d=1,n=3,i=1; for(;d<n?i<=n:i>=n;i+=d){yield i}", Int(2)},
		{"let d=-1,n=-3,i=1; for(;d<n?i<=n:i>=n;i+=d){yield i}", Int(0)},
	} {
		rt := New()
		v, err := rt.RunScript("numeric", "(function(){const it=(function*(step){"+tc.body+"})(3);it.next();return it})()")
		if err != nil {
			t.Fatal(err)
		}
		g := v.obj().internal.(*generator)
		result, ok := g.resumeNumbers(rt)
		if !ok || result != tc.want || g.state != genSuspendedYield || g.lastOp != opYield {
			t.Errorf("%s: got %v %v, want %v\n%s", tc.body, result.Export(), ok, tc.want.Export(), g.frame.code.disassemble())
		}
	}
}

func TestGeneratorNumericRollback(t *testing.T) {
	for _, tc := range []struct {
		body      string
		interrupt bool
	}{
		{"let x=0; yield x; x++; x++; yield x", false},
		{"let x=0; yield x; x++; return x", false},
		{"let x=0; yield x; x++; yield read(x)", false},
		{"let x=0; let v=yield x; yield v", false},
		{"let x=0; yield x; x++; yield x", true},
		{"let x='0'; yield x; x++; yield x", false},
		{"let x=0n; yield x; x++; yield x", false},
		{"let x=0; yield x; x++; while(true){}", false},
	} {
		rt := New()
		v, err := rt.RunScript("rollback", "(function(){const it=(function*(){"+tc.body+"})();it.next();return it})()")
		if err != nil {
			t.Fatal(err)
		}
		g := v.obj().internal.(*generator)
		before := g.frame
		saved := slices.Clone(g.saved)
		if tc.interrupt {
			rt.Interrupt("stop")
		}
		if _, ok := g.resumeNumbers(rt); ok || g.frame != before || !slices.Equal(saved, g.saved) {
			t.Errorf("failed probe changed generator for %s", tc.body)
		}
	}
}

func TestGeneratorNumericEffects(t *testing.T) {
	for name, body := range map[string]string{
		"close": `
    let clean=0;
    function* make(){try{for(let i=0;i<20;i++)yield i}finally{clean++}}
    let s=0;for(let i of make()){s+=i;if(i===4)break}
    return s===10&&clean===1;`,
		"throw": `
    function* make(){try{for(let i=0;i<9;i++)yield i}catch(x){yield x}}
    const it=make(); let sum=0;
    for(let i of it){sum+=i;if(i===4) {if(it.throw(20).value!==20)return false}}
    return sum===10;`,
		"yield delegate": `
    function* a(){let i=5;while(i>0){yield i;i--}}
    function* b(){yield* a();yield* a()}
    let s="";for(let v of b())s+=v;
    return s==="5432154321";`,
		"coercion": `
    let effects=0;
    function* g(){let x=0;yield x;x+={valueOf(){effects++;return 5}};yield x}
    let s=0;for(let x of g())s+=x;
    return s===5&&effects===1;`,
		"custom next": `
    function* g(){for(let i=0;i<4;i++)yield i}
    let n=0,s=0,it=g();const next=it.next;
    it.next=function(){n++;return next.call(this)};
    for(let i of it)s+=i;
    return s===6&&n===5;`,
		"signed zero": `
    function* g(){let x=-0;yield x;x*=2;yield x;yield x*Infinity}
    const a=[];for(let v of g())a.push(v);
    return Object.is(a[1],-0)&&Number.isNaN(a[2]);`,
	} {
		t.Run(name, func(t *testing.T) {
			v, err := New().RunScript("effects", "(function(){"+body+"})()")
			if err != nil || !v.BoolValue() {
				t.Fatalf("%v %v", v.Export(), err)
			}
		})
	}
}

func TestGeneratorNumericDifferential(t *testing.T) {
	for _, step := range []string{"i++", "i--", "i+=3", "i-=2", "i*=2", "i*= -1"} {
		for _, yield := range []string{"i", "i*2+3", "i>=5", "i+Number('2')"} {
			body := fmt.Sprintf(`
      function* make(a){
        let i=a;
        while(true){ yield %s; %s; }
      }
      const slow=make(2);
      let k=0;
      for(const x of make(2)){
         const y=slow.next();
         if(y.done||!Object.is(x,y.value))throw Error([x,y.value,k]);
         if(++k===48)break;
      }
      k`, yield, step)
			got, err := New().RunScript("diff", body)
			if err != nil || got != Int(48) {
				t.Fatalf("%s / %s: %v %v", step, yield, got.Export(), err)
			}
		}
	}
}
