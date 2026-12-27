package engine

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"sync/atomic"
	"testing"

	"browser/internal/printraster"
)

func TestDeferredScreenConsumers(t *testing.T) {
	setBudget(t, syncDecodeMax, 0)
	data := solidPNG(t, 400, 400, budgetColors[0])
	for _, tc := range []struct{ name, body string }{
		{"poster", `<video width=400 height=400 poster="/a.png"></video>`},
		{"button", `<input type=image src="/a.png">`},
		{"content", `<style>div::before{content:url(/a.png)}</style><div></div>`},
		{"marker", `<style>li{list-style-image:url(/a.png);list-style-position:inside}</style><ul><li>x</li></ul>`},
		{"shared", `<img style="display:none" src="/a.png"><video width=400 height=400 poster="/a.png"></video>`},
		{"background", `<div style="width:400px;height:400px;background:url(/a.png)"></div>`},
		{"image", `<img src="/a.png">`},
		{"svg", `<svg width="400" height="400"><image width="400" height="400" href="/a.png"/></svg>`},
		{"foreign", `<svg width="400" height="400"><foreignObject width="400" height="400"><img src="/a.png"></foreignObject></svg>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := imgServer(t, "<!doctype html>"+tc.body, map[string][]byte{"/a.png": data})
			var painted atomic.Bool
			tp := newTestPage(t, false, func(c *Config) {
				c.OnFrame = func(m *image.RGBA, _ image.Rectangle) {
					for y := 10; y < m.Rect.Max.Y; y += 20 {
						for x := 10; x < m.Rect.Max.X; x += 20 {
							if m.RGBAAt(x, y) == rgbaOf(budgetColors[0]) {
								painted.Store(true)
								return
							}
						}
					}
				}
			})
			tp.load(u + "/p")
			tp.waitFor("red screen pixels", func(*Doc) bool { return painted.Load() })
		})
	}
}

func TestDeferredAdmission(t *testing.T) {
	t.Parallel()
	data := solidPNG(t, 400, 400, budgetColors[0])
	u := imgServer(t, `<!doctype html><div style="height:6000px"></div>
 <img src="/image"><video poster="/poster"></video>
 <input type=image src="/button"><div style="height:100px;background:url(/bg)"></div>
 <style>li{list-style-image:url(/marker)}p::before{content:url(/content)}</style>
 <ul><li>x</li></ul><p></p>`, map[string][]byte{
		"/image": data, "/poster": data, "/button": data, "/bg": data, "/marker": data, "/content": data,
	})
	tp := newTestPage(t, false, func(c *Config) { c.OnFrame = nil })
	tp.load(u + "/p")
	tp.do(func(d *Doc) { d.Layout() })
	tp.idle()
	tp.do(func(d *Doc) {
		for _, path := range []string{"/image", "/bg", "/poster", "/button", "/marker", "/content"} {
			want := path == "/image" || path == "/bg"
			e := d.ds.images[u+path]
			if e == nil || e.state != imgOK || e.evicted != want || (e.rgba.Stride == 0) != want {
				t.Errorf("%s: expected deferred=%v", path, want)
			}
		}
	})
}

func TestDeferredPrintPages(t *testing.T) {
	data := solidPNG(t, 400, 400, budgetColors[0])
	files := map[string][]byte{"/a": data, "/b": data, "/c": data, "/d": data}
	const gallery = `<style>img{display:block;break-after:page}</style><img id=a src="/a"><img id=b src="/b"><img src="/c"><img src="/d">`
	const media = `<style>#print{display:none}@media print{img{display:none}#print{display:block}}</style><img id=a src="/a"><img id=b src="/b"><img id=print src="/c">`
	for _, tc := range []struct {
		name, body, pages string
		count             int
	}{
		{"all", gallery, "", 4}, {"range", gallery, "4", 1}, {"media", media, "", 1},
	} {
		for _, mode := range []string{"preview", "pdf"} {
			t.Run(tc.name+"/"+mode, func(t *testing.T) {
				u := imgServer(t, "<!doctype html>"+tc.body, files)
				tp := newTestPage(t, false, func(c *Config) { c.OnFrame = nil })
				tp.load(u + "/p")
				setBudget(t, &pageImageBudget, 1400000)
				if tc.body == media || tc.pages != "" {
					tp.do(func(d *Doc) {
						tp.mem.tick++
						for _, id := range []string{"a", "b"} {
							if e := entryOf(d, id); e == nil || !d.ds.useImage(e) {
								t.Error("missing screen image")
							}
						}
					})
				}
				ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
				defer cancel()
				s := PrintSettings{PageRanges: tc.pages}
				count := 0
				check := func(m *image.RGBA) {
					count++
					if got := m.RGBAAt(100, 100); got != rgbaOf(budgetColors[0]) {
						t.Errorf("page %d: %v", count, got)
					}
				}
				if mode == "preview" {
					pages, _, err := tp.PrintPreview(ctx, s, 1, 10)
					if err != nil {
						t.Fatal(err)
					}
					for _, m := range pages {
						check(m)
					}
				} else {
					pdf, _, err := tp.PrintToPDF(ctx, s)
					if err != nil {
						t.Fatal(err)
					}
					if err := printraster.Render(ctx, pdf, 72, func(pg printraster.Page) error { check(pg.Img); return nil }); err != nil {
						t.Fatal(err)
					}
				}
				if count != tc.count {
					t.Errorf("got %d pages, want %d", count, tc.count)
				}
			})
		}
	}
}

func TestDeferredPDFJPEG(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 400, 400)), nil); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []bool{true, false} {
		data := buf.Bytes()
		if bad {
			data = data[:len(data)-500]
		}
		u := imgServer(t, `<!doctype html><svg width="450" height="450"><foreignObject width="450" height="450"><img src="/a.jpg"></foreignObject></svg>`, map[string][]byte{"/a.jpg": data})
		tp := newTestPage(t, false, func(c *Config) { c.OnFrame = nil })
		tp.load(u + "/p")
		tp.do(func(d *Doc) { provider{d.ds}.PrefetchBackground(u + "/a.jpg") })
		tp.idle()
		tp.do(func(d *Doc) {
			e := d.ds.images[u+"/a.jpg"]
			if e == nil || e.state != imgOK || !e.evicted || d.ds.jpegSource()(e.img) != nil {
				t.Error("expected a deferred JPEG ineligible for passthrough")
			}
		})
		ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
		pdf, _, err := tp.PrintToPDF(ctx, PrintSettings{})
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(pdf, []byte("/DCTDecode")) == bad {
			t.Errorf("wrong JPEG passthrough for truncated=%v", bad)
		}
	}
}
