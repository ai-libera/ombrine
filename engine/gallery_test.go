package engine

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"browser/netload"
	"browser/platform"
)

func galleryPNG() []byte {
	m := image.NewRGBA(image.Rect(0, 0, 8, 4))
	m.SetRGBA(3, 2, color.RGBA{R: 255, A: 255})
	var b bytes.Buffer
	_ = png.Encode(&b, m)
	return b.Bytes()
}

func TestGalleryDocument(t *testing.T) {
	t.Parallel()
	data := galleryPNG()
	var requests atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/photo.png" {
			requests.Add(1)
		}
		w.Header().Set("Content-Type", "image/png")
		w.Write(data)
	}))
	defer s.Close()
	tp := newTestPage(t, true)
	tp.load(s.URL + "/photo.png")
	tp.do(func(d *Doc) {
		if d.ds.scripting || !agentInternal(d.ds) || d.ds.doc.GetElementByID("gallery") == nil {
			t.Error("missing scriptless viewer")
		}
	})
	if requests.Load() != 1 {
		t.Errorf("%d image requests", requests.Load())
	}
	checkGalleryPixel(t, tp)
}

func checkGalleryPixel(t *testing.T, tp *testPage) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	frame, err := tp.Screenshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// The 8 by 4 image is centered below a 52 pixel toolbar.
	if got := frame.RGBAAt(399, 326); got.R < 230 || got.B > 25 || got.G > 25 {
		t.Errorf("viewer pixel %v", got)
		tp.do(func(d *Doc) {
			for _, id := range []string{"gallery", "g-stage"} {
				if el := d.ds.doc.GetElementByID(id); el != nil {
					box, _ := d.Layout().BorderBox(el)
					t.Logf("%s %v", id, box)
				}
			}
			for _, el := range d.ds.doc.GetElementByID("g-stage").Children() {
				box, _ := d.Layout().BorderBox(el)
				t.Logf("%s %v", el.GetAttr("style"), box)
			}
		})
	}
}

func TestGalleryAnimation(t *testing.T) {
	t.Parallel()
	pal := color.Palette{color.Black, color.White}
	a := image.NewPaletted(image.Rect(0, 0, 8, 4), pal)
	b := image.NewPaletted(a.Rect, pal)
	b.SetColorIndex(2, 2, 1)
	var data bytes.Buffer
	if err := gif.EncodeAll(&data, &gif.GIF{Image: []*image.Paletted{a, b}, Delay: []int{20, 20}}); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "moving.gif")
	if err := os.WriteFile(file, data.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	tp := newTestPage(t, true)
	tp.load(netload.FilePathToURL(file))
	tp.do(func(d *Doc) {
		for _, e := range d.ds.images {
			if e.anim != nil && e.anim.running {
				return
			}
		}
		t.Error("animation not running")
	})
}

func TestGalleryControls(t *testing.T) {
	t.Parallel()
	tp := newTestPage(t, false)
	dir := t.TempDir()
	data := galleryPNG()
	for _, s := range []string{"a.png", "b.png"} {
		if err := os.WriteFile(filepath.Join(dir, s), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	tp.load(netload.FilePathToURL(filepath.Join(dir, "a.png")))
	tp.do(func(d *Doc) {
		v := d.ds.gallery
		if v == nil || v.indexed || v.busy || len(v.items) != 1 || len(v.cache) != 0 {
			t.Error("unexpected sibling work on open")
		}
	})
	tp.click("g-info")
	tp.do(func(d *Doc) {
		v := d.ds.gallery
		if v == nil || !v.info || !strings.Contains(d.ds.doc.Body().TextContent(), "8 × 4") {
			t.Errorf("missing info %s", d.ds.doc.Body().TextContent())
		}
	})
	tp.key("+", 0)
	tp.do(func(d *Doc) {
		v := d.ds.gallery
		if v.zoom != 1.25 {
			t.Errorf("zoom %f", v.zoom)
		}
		v.action("rotate")
		if v.rotation != 90 {
			t.Error("rotation")
		}
		v.action("fit")
		v.touch([]*touchPt{{cx: 100, cy: 100}, {cx: 150, cy: 100}}, true)
		v.touch([]*touchPt{{cx: 100, cy: 100}, {cx: 200, cy: 100}}, false)
		if v.zoom != 2 {
			t.Errorf("pinch %f", v.zoom)
		}
	})
	tp.key("ArrowRight", 0)
	tp.waitFor("sibling", func(d *Doc) bool { return d.ds.gallery.cache[1].img != nil })
	tp.do(func(d *Doc) {
		d.ds.gallery.action("info")
		d.ds.gallery.action("fit")
		d.ds.gallery.action("rotate")
		d.ds.gallery.action("rotate")
		d.ds.gallery.action("rotate")
	})
	checkGalleryPixel(t, tp)
	tp.do(func(d *Doc) {
		v := d.ds.gallery
		if c := v.cache[1].img.RGBAAt(3, 2); c != (color.RGBA{R: 255, A: 255}) {
			t.Errorf("pixel %v", c)
		}
		v.action("play")
		v.action("interval")
		if v.timer == nil || v.interval != 10 {
			t.Error("slideshow")
		}
		v.action("play")
	})
	tp.load(netload.FilePathToURL(dir) + "/")
	tp.click("g-grid")
	tp.waitFor("tiles", func(d *Doc) bool { return len(d.ds.gallery.cache) == 2 })
	tp.do(func(d *Doc) {
		v := d.ds.gallery
		if !v.grid || !v.cache[0].thumb {
			t.Error("grid")
		}
		v.action("list")
		if len(v.cache) != 0 || !v.listing {
			t.Error("list")
		}
	})
}

func TestGalleryComic(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, name := range []string{"02.png", "01.png", "meta.xml"} {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write(galleryPNG())
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "book.cbz")
	if err := os.WriteFile(p, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	tp := newTestPage(t, true)
	tp.load(netload.FilePathToURL(p))
	tp.waitFor("cover", func(d *Doc) bool { return d.ds.gallery != nil && d.ds.gallery.cache[0].img != nil })
	tp.do(func(d *Doc) {
		v := d.ds.gallery
		if v.blocking || v.blockTimer != nil {
			t.Error("comic blocker retained after rendering")
		}
		if !v.comic || len(v.items) != 2 || v.items[0].name != "01.png" {
			t.Error("comic order")
		}
		for _, fit := range []string{"width", "height"} {
			v.action(fit)
			pt := &touchPt{cx: 200, cy: 100}
			v.touch([]*touchPt{pt}, true)
			pt.cx = 100
			v.touch([]*touchPt{pt}, false)
			v.endTouch(pt)
			if v.index != 0 || v.x != -100 {
				t.Errorf("%s pan changed page or position: %d %g", fit, v.index, v.x)
			}
		}
		v.touch([]*touchPt{{cx: 200, cy: 100}}, true)
		d.ds.p.touchCancel(platform.TouchEvent{})
		if v.gesture {
			t.Error("cancelled gesture still active")
		}
		v.action("double")
		v.action("rtl")
		v.action("width")
	})
	tp.waitFor("spread", func(d *Doc) bool { return d.ds.gallery.cache[1].img != nil })
	tp.do(func(d *Doc) {
		v := d.ds.gallery
		if !v.rtl || v.scale != 50 {
			t.Errorf("spread scale %g", v.scale)
		}
		v.action("height")
		if v.scale != 137 {
			t.Errorf("height scale %g", v.scale)
		}
	})
}

func TestGalleryBudget(t *testing.T) {
	t.Parallel()
	data := galleryPNG()
	binary.BigEndian.PutUint32(data[16:], 20000)
	binary.BigEndian.PutUint32(data[20:], 20000)
	binary.BigEndian.PutUint32(data[29:], crc32.ChecksumIEEE(data[12:29]))
	if _, _, _, _, _, ok := rasterInfo(data); ok {
		t.Error("oversized image accepted")
	}
	var buf bytes.Buffer
	m := image.NewRGBA(image.Rect(0, 0, 640, 320))
	draw.Draw(m, m.Rect, image.NewUniform(color.RGBA{G: 255, A: 255}), image.Point{}, draw.Src)
	_ = png.Encode(&buf, m)
	tp := newTestPage(t, false)
	tp.load("about:blank")
	tp.do(func(d *Doc) {
		v := galleryViewer{ds: d.ds, grid: true, items: make([]galleryItem, 10000)}
		lo, hi := v.span()
		if lo != 0 || hi != 20 {
			t.Errorf("visible %d..%d", lo, hi)
		}
		v.index = 9999
		lo, hi = v.span()
		if lo != 9980 || hi != 10000 {
			t.Error("pagination")
		}
		b := v.decode(buf.Bytes(), true)
		defer d.ds.releaseImageBytes(b.cost)
		if b.img == nil || b.img.Rect != image.Rect(0, 0, 192, 96) || b.cost != 192*96*4 || b.img.RGBAAt(95, 40).G != 255 {
			t.Errorf("thumbnail %+v", b)
		}
	})
}

func TestGalleryEXIF(t *testing.T) {
	t.Parallel()
	// Make and date, plus a LONG pointer to a GPS IFD with a decoy model.
	tags := []byte("II*\x00\x08\x00\x00\x00\x03\x00" +
		"\x0f\x01\x02\x00\x04\x00\x00\x00Cam\x00" +
		"\x32\x01\x02\x00\x04\x00\x00\x00Jan\x00" +
		"\x25\x88\x04\x00\x01\x00\x00\x00\x32\x00\x00\x00" +
		"\x00\x00\x00\x00\x01\x00\x10\x01\x02\x00\x04\x00\x00\x00GPS\x00\x00\x00\x00\x00")
	if got := galleryTIFF(tags); got != "Cam Jan" {
		t.Errorf("make and date %q", got)
	}
	b := []byte("II*\x00\x08\x00\x00\x00\x02\x00\x10\x01\x02\x00\x04\x00\x00\x00Cam\x00\x25\x88\x02\x00\x04\x00\x00\x00GPS\x00")
	jpeg := append([]byte("\xff\xd8\xff\xe1\x00"), byte(len(b)+8))
	jpeg = append(jpeg, []byte("Exif\x00\x00")...)
	jpeg = append(jpeg, b...)
	if got := galleryMetadata(jpeg); got != "Cam" {
		t.Errorf("JPEG metadata %q", got)
	}
	if s := galleryTIFF(b); s != "Cam" {
		t.Errorf("metadata %q", s)
	}
	for i := range b {
		galleryTIFF(b[:i])
	}
}

func BenchmarkGalleryFirstGrid500(b *testing.B) {
	dir := b.TempDir()
	var buf bytes.Buffer
	_ = png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 640, 320)))
	for i := range 500 {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%05d.png", i)), buf.Bytes(), 0600); err != nil {
			b.Fatal(err)
		}
	}
	u, err := netload.ParseURL(netload.FilePathToURL(dir))
	if err != nil {
		b.Fatal(err)
	}
	l := netload.NewLoader()
	resp, err := l.Fetch(context.Background(), netload.Request{URL: u, Dest: netload.DestDocument})
	if err != nil {
		b.Fatal(err)
	}
	ds := &docState{p: &Page{}, ctx: context.Background()}
	v := galleryViewer{ds: ds, local: resp.LocalGallery()}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		names := v.local.Names()
		sort.Strings(names)
		if len(names) != 500 {
			b.Fatal(len(names))
		}
		var cached []galleryBitmap
		for _, name := range names[:20] {
			tile := v.decode(v.local.Read(name), true)
			if tile.img == nil {
				b.Fatal(name)
			}
			cached = append(cached, tile)
		}
		b.ReportMetric(float64(ds.p.mem.imgBytes.Load()), "cache-B")
		for _, tile := range cached {
			ds.releaseImageBytes(tile.cost)
		}
	}
}

func TestGalleryInheritedCSP(t *testing.T) {
	t.Parallel()
	data := galleryPNG()
	payload := strings.Trim(strings.ReplaceAll(fmt.Sprint(data), " ", ","), "[]")
	policy := cspHdr("default-src 'none'; script-src 'nonce-abc'")
	s := newCSPServer(t, map[string]cspPage{
		"/blob": {hdr: policy, body: `<a id="open">open</a><script nonce="abc">
document.getElementById("open").href = URL.createObjectURL(new Blob([new Uint8Array([` + payload + `])],{type:"image/png"}))
</script>`},
		"/popup": {hdr: policy, body: `<button id="open">open</button><script nonce="abc">
document.getElementById("open").onclick = function(){ window.open() }
</script>`},
	})
	check := func(t *testing.T, tp *testPage, scheme string) {
		t.Helper()
		tp.idle()
		tp.do(func(d *Doc) {
			if d.ds.gallery == nil || d.ds.url.Scheme != scheme || d.ds.cspList() != nil || d.ds.scripting {
				t.Errorf("viewer scheme=%s inherited=%v scripting=%v", d.ds.url.Scheme, d.ds.cspList() != nil, d.ds.scripting)
			}
		})
		checkGalleryPixel(t, tp)
	}
	t.Run("blob", func(t *testing.T) {
		tp := newWebPage(t)
		tp.load(s.URL + "/blob")
		tp.click("open")
		tp.waitFor("blob image", func(d *Doc) bool { return d.ds.gallery != nil })
		check(t, tp, "blob")
	})
	t.Run("data", func(t *testing.T) {
		// Renderer-initiated top-level data: navigations are forbidden.
		// Navigate the initial popup from the browser, with opener CSP.
		h := newPopupHarness(t)
		h.opener.load(s.URL + "/popup")
		h.opener.click("open")
		tp, _ := h.popup()
		tp.idle()
		tp.do(func(d *Doc) {
			if d.ds.cspList() == nil {
				t.Error("missing popup CSP")
			}
		})
		tp.load("data:image/png;base64," + base64.StdEncoding.EncodeToString(data))
		check(t, tp, "data")
	})
}

func TestGalleryNext(t *testing.T) {
	t.Parallel()
	// Stop can also arrive between committing a response and parsing
	// the browser-generated controls.
	t.Run("before parse", func(t *testing.T) {
		tp := newTestPage(t, false)
		tp.do(func(d *Doc) {
			u := mustURL(t, "https://example.test/a.png")
			ds := tp.newDoc(u)
			defer ds.destroy()
			ds.loadResponse(&netload.Response{URL: u, ContentType: "image/png", Status: 200, Body: galleryPNG()})
			ds.stopLoading()
			ds.abortParsing()
			ds.parseStep()
			if ds.doc.GetElementByID("g-stage") == nil || !ds.gallery.busy {
				t.Error("Stop discarded the controls or the original image")
			}
		})
	})
	for _, name := range []string{"a", "a.png"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			for _, file := range []string{name, "b.png"} {
				if err := os.WriteFile(filepath.Join(dir, file), galleryPNG(), 0600); err != nil {
					t.Fatal(err)
				}
			}
			tp := newTestPage(t, false)
			tp.load(netload.FilePathToURL(filepath.Join(dir, name)))
			if name == "a.png" {
				tp.Stop()
				tp.waitFor("stop", func(d *Doc) bool { return d.ds.ctx.Err() != nil })
				// Force the reader to wait for admission after Stop.
				func() {
					for range cap(galleryReads) {
						select {
						case galleryReads <- struct{}{}:
							defer func() { <-galleryReads }()
						case <-time.After(testTimeout):
							t.Fatal("read slots busy")
						}
					}
					tp.key("ArrowRight", 0)
					tp.waitFor("queued read", func(d *Doc) bool { return d.ds.gallery.indexed && d.ds.gallery.busy })
				}()
			} else {
				tp.key("ArrowRight", 0)
			}
			tp.waitFor("sibling of "+name, func(d *Doc) bool { return d.ds.gallery.cache[1].img != nil })
		})
	}
}

func TestGalleryWorkerFailure(t *testing.T) {
	t.Parallel()
	tp := newTestPage(t, false)
	tp.load("about:blank")
	tp.do(func(d *Doc) {
		// An uninitialized ZIP file panics on Open. A failed thumbnail
		// must complete once, without retrying on the next render.
		v := &galleryViewer{ds: d.ds, closed: make(chan struct{}), grid: true,
			items: []galleryItem{{file: &zip.File{}}}, cache: make(map[int]galleryBitmap)}
		d.ds.gallery = v
		v.schedule()
	})
	tp.waitFor("failed thumbnail", func(d *Doc) bool {
		v := d.ds.gallery
		return !v.busy && v.cache[0].thumb && v.cache[0].img == nil
	})
}

func TestGalleryClose(t *testing.T) {
	t.Parallel()
	timer := time.AfterFunc(time.Hour, func() {})
	defer timer.Stop()
	v := &galleryViewer{blockTimer: timer, closed: make(chan struct{})}
	v.close()
	if timer.Stop() || v.blockTimer != nil {
		t.Error("close left load timer running")
	}
	select {
	case <-v.closed:
	default:
		t.Error("close left reader waiting")
	}
}

func TestGalleryNavigationScope(t *testing.T) {
	t.Parallel()
	tp := newWebPage(t)
	tp.load("about:blank")
	for _, r := range []NewTabRequest{
		{URL: "data:image/png;base64," + base64.StdEncoding.EncodeToString(galleryPNG())},
		{URL: "data:text/html,<title>active</title>", OpenImage: true},
		{URL: "data:image/svg+xml,<svg/>", OpenImage: true},
	} {
		r.Initiator = "https://example.test/"
		tp.NavigateNewTab(r)
		tp.idle()
		if got := tp.url(); got != "about:blank" {
			t.Fatalf("unexpected navigation to %q", got)
		}
	}
	s := newCSPServer(t, map[string]cspPage{"/": {body: `<a id="open">open</a><script>
document.getElementById("open").href=URL.createObjectURL(new Blob(["<title>active</title>"],{type:"text/html"}))
</script>`}})
	tp.load(s.URL + "/")
	tp.click("open")
	tp.stays(s.URL + "/")
}
