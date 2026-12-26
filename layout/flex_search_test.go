package layout

import (
	"math"
	"testing"
)

func TestFlexSearchControls(t *testing.T) {
	for _, tc := range []struct {
		name, extra                         string
		inputWidth, buttonLeft, buttonWidth float64
	}{
		{"overlap", "", 300, 260, 48},
		{"border-box", "input,button{box-sizing:border-box;flex-grow:0}", 300, 260, 48},
		{"grow-input", "input{flex-grow:1}", 320, 280, 48},
		{"grow-button", "button{flex-grow:1}", 300, 260, 68},
		{"no-overlap", "button{margin-left:0} div{width:360px}", 300, 308, 48},
		{"shrink", "button{margin-left:0;flex-shrink:0}", 272, 280, 48},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := layoutHTML(t, `<!doctype html><style>
				div{display:flex;width:320px}
				input{width:300px;border:1px solid #333}
				button{position:relative;z-index:2;margin-left:-48px;width:48px;border:1px solid #333}
				`+tc.extra+`</style>
				<div><input id=i type=search placeholder="Search the site"><button id=b type=submit aria-label="Search"></button></div>`, 600, 400)
			i, b := p.box("i"), p.box("b")
			if math.Abs(i.Min.X-8) > .01 || math.Abs(i.W()-tc.inputWidth) > .01 ||
				math.Abs(b.Min.X-tc.buttonLeft) > .01 || math.Abs(b.W()-tc.buttonWidth) > .01 {
				t.Errorf("input and button (left, width) = (%g, %g), (%g, %g), want (8, %g), (%g, %g)",
					i.Min.X, i.W(), b.Min.X, b.W(), tc.inputWidth, tc.buttonLeft, tc.buttonWidth)
			}
		})
	}
}
