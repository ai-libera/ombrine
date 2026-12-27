package layout

import "testing"

func TestFlexSafeStaticPosition(t *testing.T) {
	for _, tt := range []struct {
		style string
		x, y  float64
	}{
		{"align-items:safe center", -10, 0},
		{"flex-direction:column;align-items:safe center", 0, -10},
		{"flex-direction:column;align-items:safe center;direction:rtl", -20, -10},
		{"align-items:unsafe center;justify-content:safe center", 0, -10},
	} {
		p := layoutHTML(t, `<div style="display:flex;position:relative;width:50px;height:50px;justify-content:center;`+tt.style+`">
			<div id=a style="position:absolute;width:70px;height:70px"></div></div>`, 400, 400)
		_, r := p.tr.Offset(p.doc.GetElementByID("a"))
		if r.Min.X != tt.x || r.Min.Y != tt.y {
			t.Errorf("%s offset %v, want (%v,%v)", tt.style, r.Min, tt.x, tt.y)
		}
	}
}
