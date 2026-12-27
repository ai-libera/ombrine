package engine

import (
	"image"
	"strings"
	"testing"

	"browser/js"
)

func TestInspectBudgetsPanel(t *testing.T) {
	t.Parallel()
	target := loadPage(t, `<script>window.greeting="hello"</script>`)
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=engine&tool=budgets")
	waitText(t, tp, "resource budgets", "Frame buffers")
	text := docText(tp)
	for _, name := range []string{"DOM weight", "Decoded images", "Web fonts", "JavaScript", "Recorded bytecode", "Layout passes", "Tile cache", "MiB"} {
		if !strings.Contains(text, name) {
			t.Errorf("missing %q in budget panel: %s", name, text)
		}
	}
}

func TestInspectBudgetsData(t *testing.T) {
	server := newServer(t, map[string]string{"/p": `<script>window.greeting="hello"</script><p>Budget</p>`})
	target := newWebPage(t, func(c *Config) { c.Inspect = fakeInspectHost{} })
	target.load(server.URL + "/p")
	target.do(func(d *Doc) {
		ds := d.ds
		p := ds.p
		p.domBudget.SetLimits(512<<20, 123456)
		rt := scriptRuntime(ds)
		rt.SetMemoryLimit(72 << 20)
		domWeight, nodes := p.domBudget.Usage()
		jsWeight, layouts := rt.MemoryUsage(), ds.layouts
		v := inspectBudgets(d)
		if len(v.Groups) != 3 {
			t.Errorf("missing groups: %+v", v)
			return
		}
		tab, doc, render := v.Groups[0].Rows, v.Groups[1].Rows, v.Groups[2].Rows
		if tab[0].Used != domWeight || tab[0].Limit != 512<<20 || tab[1].Used != nodes || tab[1].Limit != 123456 || !tab[1].Count {
			t.Errorf("wrong DOM usage or limits: %+v", tab)
		}
		if tab[2].Used != p.mem.imgBytes.Load() || tab[2].Limit != pageImageBudget.Load() || tab[3].Used != p.mem.fontBytes.Load() || tab[3].Limit != pageFontBudget.Load() {
			t.Errorf("page image and font counters: %+v", tab)
		}
		if doc[0].Used != jsWeight || doc[0].Limit != 72<<20 || doc[2].Used != int64(ds.sources.bytes) || doc[2].Used == 0 {
			t.Errorf("document counters: %+v", doc)
		}
		if doc[1].Used == 0 || doc[1].Used != int64(rt.DebugBytecodeBytes()) || doc[1].Limit != int64(js.DebugBytecodeLimit) {
			t.Errorf("bytecode archive counters: %+v", doc[1])
		}
		if ds.layouts != layouts || jsWeight != rt.MemoryUsage() {
			t.Error("reading budgets forced layout or changed JS accounting")
		}
		if render[0].Used != int64(p.tiles.bytes) || render[0].Limit != tileBudget.Load() {
			t.Errorf("tile counters: %+v", render)
		}
		h1, h2 := newFNV(), newFNV()
		v.hash(h1)
		d.Document().Body().AppendChild(d.Document().CreateElement("button"))
		inspectBudgets(d).hash(h2)
		if h1.sum == h2.sum || tab[1].Used != nodes {
			t.Error("snapshot did not isolate a live DOM change")
		}
	})
}

func TestInspectBudgetsFrameBytes(t *testing.T) {
	t.Parallel()
	frame := func() *image.RGBA { return image.NewRGBA(image.Rect(0, 0, 20, 10)) }
	p := &Page{frame: frame()}
	p.comp.prev, p.comp.buf = frame(), frame()
	p.vv.on, p.vv.out = true, frame()
	dirty := image.Rect(1, 2, 3, 4)
	p.comp.readDirty = dirty
	if got := inspectFrameBytes(p); got != 4*20*10*4 || p.comp.readDirty != dirty {
		t.Fatalf("frame bytes %d, damage %v", got, p.comp.readDirty)
	}
	p.comp.mu.Lock()
	defer p.comp.mu.Unlock()
	if n := inspectFrameBytes(p); n != -1 {
		t.Errorf("locked compositor: %d", n)
	}
}

func TestInspectBudgetsDisplay(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		used, limit int64
		fill        int
		text        string
	}{
		{0, 0, 0, "—"}, {0, 100, 0, "0%"}, {1, 1000, 1, "<1%"}, {999, 1000, 99, "99%"}, {5, 4, 100, "125%"},
	} {
		r := inspectBudgetRow{Used: c.used, Limit: c.limit}
		if r.Fill() != c.fill || r.Percent() != c.text {
			t.Errorf("%+v => %d, %s", r, r.Fill(), r.Percent())
		}
	}
	if v := inspectBudgets(&Doc{ds: &docState{ipage: &internalDoc{}}}); len(v.Groups) != 0 {
		t.Error("collected internal page")
	}
	if v := inspectBudgets(&Doc{ds: &docState{parent: &docState{}}}); len(v.Groups) != 0 {
		t.Error("collected child document")
	}
}
