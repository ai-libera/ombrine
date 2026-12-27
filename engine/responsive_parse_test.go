package engine

import (
	"testing"

	"browser/css"
)

func TestResponsiveDescriptors(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"a 1.0w", "a 1e0w", "a +1x", "a 1.x", "a 1w 1.0h", "a \u00a01w", "a (, b", "a -1x", "a 0w"} {
		if got := parseSrcset(s); len(got) != 0 {
			t.Errorf("%q accepted as %v", s, got)
		}
	}
	for _, s := range []string{"a 0x", "a -0x", "a .5e+1x", "a 1w\t2h", "bad (a,b), a"} {
		if got := parseSrcset(s); len(got) != 1 || got[0].url != "a" {
			t.Errorf("%q produced %v", s, got)
		}
	}
}

func TestResponsiveSizes(t *testing.T) {
	t.Parallel()
	env := css.MediaEnv{Width: 800, Height: 600, DPR: 1}
	ds := docState{p: &Page{devW: 800, devH: 600, dpr: 1}, printMedia: &env}
	for s, want := range map[string]float64{
		"calc(0px / 0)": 800, "calc(-1px / 0)": 800, "calc(1px / 0), 9px": 9,
		"calc(10px * (1vw / 1vw - 2))": 0, "calc(0vw / 0), 7px": 7,
		"(min-width:0) or (]) 100vw, 1px": 1,
		"all 1px":                         800, "not print 100vw, 1px": 1,
		"-0": 0, "1in": 96, "10vh": 60, "2rem": 32, "/**/ 5px /**/": 5,
		"(min-width: 700px) min(10vw, 100px), 20px": 80,
		"(min-width: 900px) 20px, calc(1px + 2px)":  3,
		"-3px, 20%, 4px": 4, "min(-5px, 3px)": 0, "x(x(),1px": 800,
	} {
		if got := ds.sizesWidth(s); got != want {
			t.Errorf("%q got %g want %g", s, got, want)
		}
	}
}
