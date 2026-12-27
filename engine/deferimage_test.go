package engine

import (
	"fmt"
	"image"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDeferredImageMetadata(t *testing.T) {
	setImageFarQuiet(t, 0)
	u := imgServer(t, `<!doctype html><div style="height:12000px"></div>
<img id=far srcset="/i/a.png 2x" onload="console.log('loaded:'+this.complete+':'+this.naturalWidth+':'+this.naturalHeight)">`,
		map[string][]byte{"/i/a.png": solidPNG(t, 800, 600, budgetColors[0])})
	tp := newWebPage(t)
	tp.load(u + "/p")
	if !tp.logs.has("log loaded:true:400:300") {
		t.Errorf("load event: %v", tp.logs.get(""))
	}
	tp.do(func(d *Doc) {
		b, ok := d.Layout().BorderBox(d.Document().GetElementByID("far"))
		if !ok || b.W() != 400 || b.H() != 300 {
			t.Errorf("intrinsic box %v", b)
		}
		e := entryOf(d, "far")
		if e == nil || !e.evicted || e.decodeDur != 0 || e.cost != 0 || e.decoding {
			t.Error("offscreen metadata read allocated pixels")
		}
	})
	tp.Eval(`document.getElementById('far').decode().then(()=>console.log('decoded'))`)
	tp.waitFor("explicit decode", func(*Doc) bool { return tp.logs.has("log decoded") })
	tp.do(func(d *Doc) {
		e := entryOf(d, "far")
		if e.evicted || e.cost != 800*600*4 || e.rgba.RGBAAt(0, 0) != rgbaOf(budgetColors[0]) {
			t.Error("decode resolved without pixels")
		}
	})
}

func TestDeferredImagePendingDecode(t *testing.T) {
	t.Parallel()
	u := imgServer(t, `<!doctype html><body><script>
var i = new Image(); i.id = "pending"; i.style.display = "none";
document.body.appendChild(i); i.src = "/i/a.png";
i.decode().then(()=>console.log("ready"), e=>console.log(e.name))
</script>`, map[string][]byte{"/i/a.png": solidPNG(t, 640, 480, budgetColors[1])})
	tp := newWebPage(t)
	tp.load(u + "/p")
	tp.waitFor("pending decode", func(*Doc) bool { return tp.logs.has("log ready") })
	tp.do(func(d *Doc) {
		if e := entryOf(d, "pending"); e == nil || e.evicted || e.cost == 0 {
			t.Error("pending decode resolved without pixels")
		}
	})
}

// TestDeferredImageGallery measures navigation to the first frame showing
// the top photo. Distinct URLs ensure each photo has its own bitmap.
func TestDeferredImageGallery(t *testing.T) {
	setImageFarQuiet(t, 0)
	const count = 48
	const side = 800
	data := solidPNG(t, side, side, budgetColors[0])
	files := map[string][]byte{}
	var page strings.Builder
	page.WriteString(`<!doctype html><style>body{margin:0}img{display:block}</style>`)
	for i := 0; i < count; i++ {
		path := fmt.Sprintf("/i/%d.png", i)
		files[path] = data
		if i == count-1 {
			files[path] = solidPNG(t, side, side, budgetColors[1])
		}
		fmt.Fprintf(&page, `<img id=i%d width=800 height=800 src="%s">`, i, path)
	}
	u := imgServer(t, page.String(), files)
	var first, peak atomic.Int64
	var start atomic.Int64
	tp := newTestPage(t, false, func(c *Config) {
		c.OnFrame = func(m *image.RGBA, _ image.Rectangle) {
			if m.RGBAAt(100, 100) == rgbaOf(budgetColors[0]) {
				first.CompareAndSwap(0, time.Now().UnixNano()-start.Load())
			}
		}
	})
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		tick := time.NewTicker(time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-tick.C:
				peak.Store(max(peak.Load(), tp.mem.imgBytes.Load()))
			}
		}
	}()
	defer func() { close(done); <-stopped }()
	before := rasterDecodes.Load()
	start.Store(time.Now().UnixNano())
	tp.load(u + "/p")
	tp.waitFor("first image frame", func(*Doc) bool { return first.Load() > 0 })
	tp.do(func(d *Doc) {
		used := tp.mem.imgBytes.Load()
		t.Logf("first image %v, peak charged %d, loaded %d, decodes %d", time.Duration(first.Load()), max(peak.Load(), used), used, rasterDecodes.Load()-before)
		for i := 0; i < count; i++ {
			if e := entryOf(d, fmt.Sprintf("i%d", i)); e == nil || e.state != imgOK {
				t.Errorf("image %d did not load", i)
			}
		}
		if used > 8*side*side*4 {
			t.Errorf("retained %d bytes for one visible photo", used)
		}
	})
	scrollDoc(tp, (count-1)*side)
	tp.waitPixel("last image", 100, 100, rgbaOf(budgetColors[1]))
	tp.TrimMemory(true)
	tp.do(func(d *Doc) {
		if !entryOf(d, "i0").evicted || entryOf(d, "i47").evicted {
			t.Error("pressure should drop only distant pixels")
		}
	})
	scrollDoc(tp, 0)
	tp.waitPixel("first image after pressure", 100, 100, rgbaOf(budgetColors[0]))
}

func TestDeferredImageInvalidPixels(t *testing.T) {
	t.Parallel()
	u := imgServer(t, `<!doctype html><body><script>
var i = new Image(); i.style.display = "none"; document.body.appendChild(i);
i.src = "/i/bad.png";
i.decode().then(()=>console.log("unexpected"), e=>console.log(e.name))
</script>`, map[string][]byte{"/i/bad.png": brokenPNG(t)})
	tp := newWebPage(t)
	tp.load(u + "/p")
	tp.waitFor("rejected decode", func(*Doc) bool {
		return tp.logs.has("log EncodingError") || tp.logs.has("log unexpected")
	})
	if !tp.logs.has("log EncodingError") {
		t.Error("decode resolved for corrupt pixels")
	}
}
