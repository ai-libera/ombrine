package layout

import "testing"

func TestBlockCalcSizeBasis(t *testing.T) {
	p := layoutHTML(t, `<!doctype html><style>
 div{width:calc-size(auto, size * .5);height:calc-size(auto, size * .5); padding:4px}
 section{height:50px;width:80px}
 #b{box-sizing:border-box;width:calc-size(max-content, size + 8px);height:calc-size(auto, size * -0.3)}
 </style><body style="margin:0"><div id=a><section></section></div><div id=b><section></section></div>`, 200, 200)
	if a := p.box("a"); a.W() != 104 || a.H() != 33 {
		t.Errorf("content box %v", a)
	}
	if b := p.box("b"); b.W() != 96 || b.H() != 8 {
		t.Errorf("border box %v", b)
	}
}
