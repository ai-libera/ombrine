package css

import (
	"runtime"
	"testing"
)

func TestMobileFontScale(t *testing.T) {
	eng := NewEngine(DefaultUAStylesheet())
	root := simpleTree()
	eng.SetSheets([]*Stylesheet{ParseStylesheet("body{font:16px sans-serif} #outer{width:100px} p{font-size:calc(1em + 2px)} span{font-size:1.5rem}", "", OriginAuthor)})
	for _, f := range []float64{2, 0.85, 1.3, 1} {
		eng.SetMedia(MediaEnv{DPR: 2.625, FontScale: f})
		scale := f
		if runtime.GOOS == "ios" {
			scale = 1
		}
		for id, size := range map[string]float64{"html": 16, "body": 16, "outer": 16, "p": 18, "span": 24} {
			cs := computeChain(eng, root.find(id))
			if got, want := cs.FontSize, size*scale; got != want {
				t.Errorf("%v #%s got %v want %v", f, id, got, want)
			}
			if id == "outer" && cs.GetPropertyValue("width") != "100px" {
				t.Error("box changed")
			}
		}
		if runtime.GOOS == "ios" {
			cs := eng.Compute(root, ParseDeclarations("font:-apple-system-body"), nil, PseudoNone)
			if cs.FontSize != 17*f {
				t.Errorf("body %v", cs.FontSize)
			}
		}
	}
}
