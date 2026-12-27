package layout

import "testing"

func TestEmptyMarkerBaseline(t *testing.T) {
	p := layoutHTML(t, `<!doctype html><style>li{list-style:square;font:16px/21.5px serif}</style>
 <ul><li id=a></li><li id=b>&nbsp;</li></ul>`, 400, 200)
	offset := func(id string) float64 {
		b := p.tr.boxOf[p.doc.GetElementByID(id)]
		if b == nil || b.marker() == nil {
			t.Fatalf("missing marker for %s", id)
		}
		return b.marker().Y
	}
	if a, b := offset("a"), offset("b"); a != b {
		t.Errorf("empty marker offset %g, expected %g", a, b)
	}
}
