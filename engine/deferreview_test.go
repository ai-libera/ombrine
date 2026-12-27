package engine

import (
	"context"
	"image"
	"testing"
	"time"
)

func TestDeferredCapture(t *testing.T) {
	setBudget(t, syncDecodeMax, 0)
	c := budgetColors[0]
	data := solidPNG(t, 400, 400, c)
	for _, tc := range []struct {
		name, body string
		full       bool
	}{
		{"viewport", `<img src="/a.png">`, false},
		{"transformed", `<img style="display:block;margin-top:900px;transform:translateY(-900px)" src="/a.png">`, false},
		{"short", `<img src="/a.png">`, true},
		{"background", `<div style="width:400px;height:4000px;background:url(/a.png)"></div>`, true},
		{"frame", `<iframe width=450 height=450 srcdoc='<img src="/a.png">'></iframe>`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := imgServer(t, "<!doctype html>"+tc.body, map[string][]byte{"/a.png": data})
			tp := newTestPage(t, false, func(c *Config) { c.OnFrame = nil })
			tp.load(u + "/p")
			ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
			defer cancel()
			var m *image.RGBA
			var err error
			if tc.full {
				m, err = tp.ScreenshotFull(ctx)
			} else {
				m, err = tp.Screenshot(ctx)
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := m.RGBAAt(100, 100); got != rgbaOf(c) {
				t.Errorf("capture pixel %v", got)
			}
		})
	}
}

func TestDeferredTiming(t *testing.T) {
	for _, mode := range []string{"headless", "gui", "async", "text"} {
		t.Run(mode, func(t *testing.T) {
			prefix := ""
			if mode == "text" {
				prefix = "<p>small text</p>"
			}
			if mode == "async" || mode == "text" {
				setBudget(t, syncDecodeMax, 0)
			}
			u := imgServer(t, `<!doctype html><script>
new PerformanceObserver(list=>{for(const e of list.getEntries()){
 if(e.name==="first-contentful-paint")console.log("fcp");
 if(e.entryType==="largest-contentful-paint" && e.id==="hero")console.log("hero");
}}).observe({entryTypes:["paint","largest-contentful-paint"]})
</script>`+prefix+`<img id=hero width=400 height=400 src="/a.png">`, map[string][]byte{"/a.png": solidPNG(t, 400, 400, budgetColors[0])})
			tp := newWebPage(t, func(c *Config) {
				if mode == "headless" {
					c.OnFrame = nil
				}
			})
			tp.load(u + "/p")
			deadline := time.Now().Add(2 * time.Second * raceSlowdown)
			for !tp.logs.has("log hero") && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
			if !tp.logs.has("log fcp") || !tp.logs.has("log hero") {
				t.Errorf("paint entries %v", tp.logs.get(""))
			}
		})
	}
}

func TestDeferredBroken(t *testing.T) {
	t.Parallel()
	u := imgServer(t, `<!doctype html><div style="height:6000px"></div><img id=bad alt="oops" src="/bad.png">`, map[string][]byte{"/bad.png": brokenPNG(t)})
	tp := newWebPage(t, func(c *Config) { c.OnFrame = nil })
	tp.load(u + "/p")
	tp.do(func(d *Doc) {
		ds := d.ds
		n := ds.doc.GetElementByID("bad")
		d.Layout()
		gen := ds.imgGen
		e := entryOf(d, "bad")
		ds.runScript(nil, `var ctx=document.createElement("canvas").getContext("2d");
 for(let j=0;j<2;j++){try{ctx.drawImage(document.getElementById("bad"),0,0)}catch(e){console.log(e.name+j)}}`, "test", false)
		if e == nil || e.evicted || ds.mem.evicted != 0 || ds.p.mem.evicted != 0 {
			t.Error("broken request still counts as evicted")
		}
		if ds.imageState(n) != imgBroken || ds.imgGen == gen {
			t.Error("decode failure did not break request and invalidate layout")
		}
		if im, _, _ := (provider{ds: ds}).ElementImage(n); im != nil {
			t.Error("layout kept placeholder")
		}
		if b, ok := d.Layout().BorderBox(n); ok && b.W() == 400 {
			t.Error("alt fallback retained intrinsic width")
		}
	})
	if !tp.logs.has("log InvalidStateError0") || !tp.logs.has("log InvalidStateError1") {
		t.Errorf("drawImage errors %v", tp.logs.get(""))
	}
}

func TestDeferredJoin(t *testing.T) {
	setBudget(t, &pageImageBudget, 400*400*4+100)
	setBudget(t, syncDecodeMax, 0)
	for _, mode := range []string{"copy", "snapshot", "promise", "fresh"} {
		t.Run(mode, func(t *testing.T) {
			c := budgetColors[1]
			u := imgServer(t, `<!doctype html><img style="display:none" id=a src="/a.png">`, map[string][]byte{"/a.png": solidPNG(t, 400, 400, c)})
			tp := newWebPage(t, func(c *Config) { c.OnFrame = nil })
			tp.load(u + "/p")
			tp.do(func(d *Doc) {
				ds := d.ds
				e := entryOf(d, "a")
				if mode != "fresh" {
					ds.redecode(e, true, false)
					if !e.decoding {
						t.Error("worker not started")
					}
				}
				switch mode {
				case "copy":
					m := copyRGBA(ds.ctxImage(ds.doc.GetElementByID("a")))
					if m == nil || m.RGBAAt(20, 20) != rgbaOf(c) {
						t.Error("copy missing pixels")
					}
				case "snapshot":
					ds.doc.GetElementByID("a").SetAttribute("style", "display:block")
					if m := tp.snapshot(false); m.RGBAAt(20, 20) != rgbaOf(c) {
						t.Error("snapshot missed pending decode")
					}
				default:
					ds.runScript(nil, `document.getElementById("a").decode().then(()=>console.log("ready"),e=>console.log(e.name))`, "test", false)
					if !e.decoding {
						t.Error("decode did not use worker")
					}
				}
			})
			if mode == "promise" || mode == "fresh" {
				tp.waitFor("promise", func(*Doc) bool { return tp.logs.has("log ready") || tp.logs.has("log EncodingError") })
				if !tp.logs.has("log ready") {
					t.Error("valid decode rejected")
				}
			}
		})
	}
}

func TestDeferredNilMetadata(t *testing.T) {
	t.Parallel()
	h := &host{ds: &docState{}}
	if w, height, ok := h.ImageMetadata(nil); w != 0 || height != 0 || ok {
		t.Error("metadata for nil image")
	}
}
