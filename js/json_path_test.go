package js

import "testing"

func TestJSONPathAndHolder(t *testing.T) {
	for name, src := range map[string]string{
		"shared":    "let o={a:1};return JSON.stringify([o,o])==='[{\"a\":1},{\"a\":1}]'",
		"holder":    "let x={a:1},root;let s=JSON.stringify(x,function(k,v){if(k==='')root=this;return v});return root['']===x && Object.keys(root).join()==='' && s==='{\"a\":1}'",
		"keys":      "let c=0,o={toJSON(k){c++;return k}};return JSON.stringify(o)==='\"\"' && JSON.stringify([o])==='[\"0\"]' && c===2",
		"deep":      "let a={},b=a;for(let i=0;i<32;i++)b=b.n={};b.leaf=4;return JSON.stringify([a,a]).split('leaf').length===3",
		"cycle":     "let a={},b=a;for(let i=0;i<35;i++)b=b.n=[{}][0];b.last=[a];try{JSON.stringify(a)}catch(e){let s=e.message;return e instanceof TypeError && s.includes('property \\'last\\'') && s.includes('index 0 closes the circle')}",
		"afterDeep": "let a=[],b=a;for(let i=0;i<9;i++)b=b[0]=[];a.push(a);try{JSON.stringify(a)}catch(e){return e instanceof TypeError && e.message.includes('index 1 closes the circle')}",
		"reentry":   "let o={get x(){return JSON.stringify({x:1})}};return JSON.parse(JSON.stringify(o)).x==='{\"x\":1}'",
	} {
		t.Run(name, func(t *testing.T) {
			v, e := New().RunScript("json-path.js", "(function(){"+src+"})()")
			if e != nil || v != Bool(true) {
				t.Fatalf("value %v error %v", v, e)
			}
		})
	}
}
