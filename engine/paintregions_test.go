package engine

import (
	"image"
	"testing"

	"browser/layout"
)

func TestPaintRegionsDirtyBoundsAndPixelEquality(t *testing.T) {
	t.Parallel()
	page := `<!doctype html><body style="margin:0;background:#eef">
<div id=a style="position:absolute;left:40px;top:220px;width:160px;height:80px;background:#c33"></div>
<div id=mid style="position:absolute;left:10px;top:340px;width:780px;height:120px;background:#3a3">mid</div>
<div id=b style="position:absolute;left:500px;top:540px;width:120px;height:40px;background:#33c"></div>
</body>`
	s := newServer(t, map[string]string{"/p": page})
	tp := newTestPage(t, false, func(c *Config) { c.Width, c.Height = 800, 600 })
	tp.load(s.URL + "/p")
	tp.do(func(d *Doc) {
		p := d.ds.p
		// Initial render populates all 3 visible bands (0, 1, 2).
		tileStep(t, d, "initial", true)
		// Drop scratch so we measure the allocation of the next paintRegions.
		p.tiles.scratch = nil
		// Mutate box #a spanning band 0 (y=220..256) and band 1 (y=256..300):
		// dirty union is ~162x82 (under 100 KiB), whereas 2 full bands are
		// 4 * 800 * 512 = 1.6 MiB.
		d.Document().GetElementByID("a").SetAttribute("style",
			"position:absolute;left:40px;top:220px;width:160px;height:80px;background:#fa0")
		tileStep(t, d, "span bands 0-1", true)
		if cap(p.tiles.scratch) == 0 {
			t.Fatal("paintRegions did not run")
		}
		if got, fullBands := cap(p.tiles.scratch), 4*800*2*tileBandDev; got > fullBands/4 {
			t.Errorf("paintRegions scratch cap = %d bytes (full 2 bands = %d), want bounded by dirty region", got, fullBands)
		}
		// Mutate two disjoint boxes in band 0 (#a) and band 2 (#b), leaving band 1 untouched.
		p.tiles.scratch = nil
		d.Document().GetElementByID("a").SetAttribute("style",
			"position:absolute;left:40px;top:220px;width:160px;height:80px;background:#09c")
		d.Document().GetElementByID("b").SetAttribute("style",
			"position:absolute;left:500px;top:540px;width:120px;height:40px;background:#c09")
		tileStep(t, d, "disjoint bands 0 and 2", true)
	})
}

func BenchmarkPaintRegions(b *testing.B) {
	doc := benchParse("<body style='margin:0;background:#eee'><div style='height:700px;background:#abc'></div>")
	tree := layout.Layout(doc, benchResolver(doc), newBenchProvider(), benchVP)
	for _, gap := range []bool{false, true} {
		name := "contiguous"
		if gap {
			name = "disjoint"
		}
		b.Run(name, func(b *testing.B) {
			tc := tileCache{w: 1280, dpr: 1}
			var ds docState
			band := func() *tileBand { return &tileBand{img: image.NewRGBA(image.Rect(0, 0, tc.w, tileBandDev))} }
			jobs := []bandRegion{{0, 0, band(), image.Rect(40, 220, 200, 256)}, {0, 1, band(), image.Rect(40, 0, 200, 44)}}
			if gap {
				jobs[1].r = jobs[1].r.Add(image.Pt(100, 50))
			}
			b.ReportAllocs()
			for b.Loop() {
				if !tc.paintRegions(&ds, tree, jobs) {
					b.Fatal("paint failed")
				}
			}
			b.ReportMetric(float64(cap(tc.scratch)), "scratch-B")
		})
	}
}

func TestSparseBatchStaysValid(t *testing.T) {
	doc := benchParse("<body style='margin:0;background:#eee'><div style='height:700px;background:#abc'></div>")
	tree := layout.Layout(doc, benchResolver(doc), newBenchProvider(), benchVP)
	tc := tileCache{w: 800, dpr: 1, bands: make(map[int]*tileBand)}
	ds := docState{p: new(Page)}
	// Only allocate two bands, but leave a gap larger than the scratch budget.
	far := int(tileBudget.Load()/int64(4*tc.w*tileBandDev)) + 1
	tc.ensureAll(&ds, tree, 0, 0, []int{far})
	if cap(tc.scratch) != 0 {
		t.Errorf("allocated %d bytes for sparse batch", cap(tc.scratch))
	}
	for _, i := range []int{0, far} {
		b := tc.bands[i]
		if !b.valid || b.failed {
			t.Errorf("band %d: valid=%t failed=%t", i, b.valid, b.failed)
		}
	}
	tc.ensureAll(&ds, tree, 0, 0, []int{far})
	if tc.stats.bandsReused != 2 {
		t.Errorf("reused %d bands, want 2", tc.stats.bandsReused)
	}
}
