package layout

import (
	"math"
	"testing"
)

func TestFlexColumnOrthogonalBaselines(t *testing.T) {
	for _, tt := range []struct {
		mode, align, wrap string
		a, b              float64
	}{
		{"vertical-lr", "baseline", "nowrap", 10, 40},
		{"vertical-rl", "baseline", "nowrap", 150, 190},
		{"vertical-lr", "last baseline", "nowrap", 150, 190},
		{"vertical-rl", "last baseline", "nowrap", 10, 40},
		{"vertical-rl", "baseline", "wrap-reverse", 10, 50},
	} {
		t.Run(tt.mode+"/"+tt.align+"/"+tt.wrap, func(t *testing.T) {
			p := layoutHTML(t, `<style>
				* {margin:0}
				main {display:flex;position:relative;width:200px;flex-flow:column `+tt.wrap+`;align-items:`+tt.align+`}
				div {writing-mode:`+tt.mode+`;font:10px/10px monospace}
				#a {margin-left:10px;padding-left:30px}
				</style><main><div id=a>x<br>x</div><div id=b>x</div></main>`, 400, 400)
			for id, want := range map[string]float64{"a": tt.a, "b": tt.b} {
				_, r := p.tr.Offset(p.doc.GetElementByID(id))
				if math.Abs(r.Min.X-want) > .01 {
					t.Errorf("%s x=%v, want %v", id, r.Min.X, want)
				}
			}
		})
	}
}
