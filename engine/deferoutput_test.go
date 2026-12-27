package engine

import (
	"context"
	"image"
	"testing"

	"browser/internal/printraster"
	"browser/textgrid"
)

func TestDeferredPrint(t *testing.T) {
	setBudget(t, syncDecodeMax, 0)
	data := solidPNG(t, 400, 400, budgetColors[0])
	for _, tc := range []struct{ name, body string }{
		{"frame", `<iframe width=450 height=450 srcdoc='<img src="/a.png">'></iframe>`},
		{"background", `<iframe width=450 height=450 srcdoc='<div style="width:400px;height:400px;background:url(/a.png)"></div>'></iframe>`},
		{"foreign", `<svg width="450" height="450"><foreignObject width="450" height="450"><img src="/a.png"></foreignObject></svg>`},
		{"svg", `<svg width="400" height="400"><image href="/a.png" width="400" height="400"/></svg>`},
	} {
		for _, mode := range []string{"preview", "pdf", "job"} {
			t.Run(tc.name+"/"+mode, func(t *testing.T) {
				body := tc.body
				if mode == "job" {
					// Only preview the first page, leaving the image cold for PDF.
					body = `<div style="break-after:page">First</div>` + body
				}
				u := imgServer(t, "<!doctype html>"+body, map[string][]byte{"/a.png": data})
				tp := newTestPage(t, false, func(c *Config) { c.OnFrame = nil })
				tp.load(u + "/p")
				if tc.name != "frame" && tc.name != "background" {
					// Headless pages may first discover these URLs at paint.
					tp.do(func(d *Doc) { provider{d.ds}.PrefetchBackground(u + "/a.png") })
					tp.idle()
					tp.do(func(d *Doc) {
						e := d.ds.images[u+"/a.png"]
						if e == nil || e.state != imgOK || !e.evicted {
							t.Error("expected a loaded deferred image")
						}
					})
				}
				ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
				defer cancel()
				s := PrintSettings{Background: true}
				red := 0
				count := func(m *image.RGBA) {
					for i := 0; i+3 < len(m.Pix); i += 4 {
						if m.Pix[i] > 200 && m.Pix[i+1] < 50 && m.Pix[i+2] < 50 && m.Pix[i+3] > 200 {
							red++
						}
					}
				}
				if mode != "pdf" {
					tp.BeginPrint()
					defer tp.EndPrint()
					pages, info, err := tp.PrintPreview(ctx, s, 1, 1)
					if err != nil {
						t.Fatal(err)
					}
					if mode == "preview" {
						count(pages[0])
					} else {
						if info.Pages < 2 || info.PreviewJob == 0 {
							t.Fatalf("missing preview job or second page: %+v", info)
						}
						s.PreviewJob = info.PreviewJob
					}
				}
				if mode != "preview" {
					pdf, _, err := tp.PrintToPDF(ctx, s)
					if err != nil {
						t.Fatal(err)
					}
					if err := printraster.Render(ctx, pdf, 72, func(pg printraster.Page) error { count(pg.Img); return nil }); err != nil {
						t.Fatal(err)
					}
				}
				if red < 50000 {
					t.Errorf("only %d red pixels", red)
				}
				tp.do(func(d *Doc) {
					if !d.ds.p.captureUntil.IsZero() {
						t.Error("capture deadline leaked")
					}
				})
			})
		}
	}
}

func TestDeferredTextGrid(t *testing.T) {
	setBudget(t, syncDecodeMax, 0)
	for _, tc := range []struct{ name, prefix string }{
		{"top", ""}, {"below", `<div style="height:2000px"></div>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := imgServer(t, "<!doctype html>"+tc.prefix+`<img id=a src="/a.png">`, map[string][]byte{"/a.png": solidPNG(t, 400, 400, budgetColors[0])})
			tp := newTestPage(t, false, func(c *Config) {
				c.OnFrame = nil
				c.TextMode = true
				c.TextImages = true
			})
			tp.load(u + "/p")
			tp.do(func(d *Doc) {
				opts := textgrid.Options{Cache: textgrid.NewImageCache()}
				d.TextGridWith(opts)
				if e := entryOf(d, "a"); e == nil || !e.evicted {
					t.Error("expected deferred source before pixel request")
				}
				opts.ImagePixels = true
				var id uint64
				for i := 0; i < 2; i++ {
					g := d.TextGridWith(opts)
					if len(g.Images) != 1 || g.Images[0].Pix == nil {
						t.Error("missing picture")
						return
					}
					im := g.Images[0]
					if got := im.Pix.RGBAAt(im.Pix.Rect.Dx()/2, im.Pix.Rect.Dy()/2); got != rgbaOf(budgetColors[0]) {
						t.Errorf("pass %d: %v", i, got)
					}
					if im.ID == 0 || i > 0 && im.ID != id {
						t.Error("expected cached picture")
					}
					id = im.ID
				}
				if !d.ds.p.captureUntil.IsZero() {
					t.Error("capture deadline leaked")
				}
			})
		})
	}
}

func TestDeferredCapturePin(t *testing.T) {
	u := imgServer(t, `<!doctype html><div style="height:2000px"></div><img id=a src="/a.png">`, map[string][]byte{"/a.png": solidPNG(t, 400, 400, budgetColors[0])})
	tp := newTestPage(t, false, func(c *Config) { c.OnFrame = nil })
	tp.load(u + "/p")
	tp.do(func(d *Doc) {
		ds := d.ds
		e := entryOf(d, "a")
		if e == nil || !ds.useImage(e) {
			t.Error("decode failed")
			return
		}
		setBudget(t, &pageImageBudget, 2*400*400*4-1)
		tp.snapshot(true)
		if e.lastUse != ds.p.mem.tick {
			t.Errorf("last use %d, capture tick %d", e.lastUse, ds.p.mem.tick)
		}
	})
}

func TestDeferredPrintEviction(t *testing.T) {
	t.Parallel()
	u := imgServer(t, `<!doctype html><img id=a src="/a.png">`, map[string][]byte{"/a.png": solidPNG(t, 400, 400, budgetColors[0])})
	tp := newTestPage(t, false, func(c *Config) { c.OnFrame = nil })
	tp.load(u + "/p")
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	tp.BeginPrint()
	defer tp.EndPrint()
	_, info, err := tp.PrintPreview(ctx, PrintSettings{}, 1, 1)
	if err != nil || info.PreviewJob == 0 {
		t.Fatalf("preview: %+v %v", info, err)
	}
	tp.do(func(d *Doc) {
		e := entryOf(d, "a")
		if e == nil {
			t.Error("missing source")
			return
		}
		d.ds.evictImage(e)
		if !e.evicted {
			t.Error("expected eviction after preview")
		}
	})
	pdf, _, err := tp.PrintToPDF(ctx, PrintSettings{PreviewJob: info.PreviewJob})
	if err != nil {
		t.Fatal(err)
	}
	if err := printraster.Render(ctx, pdf, 72, func(pg printraster.Page) error {
		if got := pg.Img.RGBAAt(100, 100); got != rgbaOf(budgetColors[0]) {
			t.Errorf("PDF after eviction: %v", got)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// A one-shot output cannot repaint when memory becomes available.
func TestDeferredPrintNoRoom(t *testing.T) {
	u := imgServer(t, `<!doctype html><img src="/a.png">`, map[string][]byte{"/a.png": solidPNG(t, 400, 400, budgetColors[0])})
	tp := newTestPage(t, false, func(c *Config) { c.OnFrame = nil })
	tp.load(u + "/p")
	setBudget(t, &pageImageBudget, 1)
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	if pages, _, err := tp.PrintPreview(ctx, PrintSettings{}, 1, 1); err != errCaptureImage || len(pages) != 0 {
		t.Error("preview silently omitted image")
	}
	if pdf, _, err := tp.PrintToPDF(ctx, PrintSettings{}); err != errCaptureImage || len(pdf) != 0 {
		t.Error("PDF silently omitted image")
	}
}
