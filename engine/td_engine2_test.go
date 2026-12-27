package engine

import (
	"fmt"
	"image/color"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestFaviconDecodeAdmission verifies that raster favicon decodes acquire a
// slot from the process-wide decode admission scheduler (decodesched.go) and
// stop waiting if the document is closed/unloaded.
func TestFaviconDecodeAdmission(t *testing.T) {
	oldSlots := decodeSlots
	decodeSlots = 2
	t.Cleanup(func() { decodeSlots = oldSlots })

	// Hold every decode slot across two pages so no slot is available.
	var pm1, pm2 pageMem
	t1, ok1 := tryAcquireDecode(&pm1, 1)
	t2, ok2 := tryAcquireDecode(&pm2, 1)
	if !ok1 || !ok2 {
		t.Fatalf("failed to saturate decode slots: %v %v", ok1, ok2)
	}
	released := false
	releaseAll := func() {
		if !released {
			released = true
			t1.release()
			t2.release()
		}
	}
	defer releaseAll()

	_, iconBytes := pngDataURL(t, 32, 32)
	s := newServer(t, map[string]string{
		"/a":        `<!DOCTYPE html><head><link rel="icon" href="/icon.png"></head><body>a`,
		"/icon.png": string(iconBytes),
	})
	rec := &platRecorder{}
	tp := newTestPage(t, false, rec.config)
	tp.load(s.URL + "/a")

	// While every decode slot is held, the raster favicon decode must wait.
	time.Sleep(150 * time.Millisecond)
	if got := len(rec.iconList()); got != 0 {
		t.Fatalf("favicon decoded (%d icons) while all %d decode slots were held", got, decodeSlots)
	}
	// Releasing the slots allows the favicon decode to proceed.
	releaseAll()
	waitUntil(t, "favicon after slot release", func() bool { return len(rec.iconList()) == 1 })
	if b := rec.iconList()[0].Bounds(); b.Dx() != 32 || b.Dy() != 32 {
		t.Errorf("favicon bounds %v, want 32x32", b)
	}
}

// TestUndoSnapshotSkipsCustomElementUpgrade verifies that taking an undo
// snapshot of a contenteditable editing host does not enqueue custom element
// upgrades for the detached snapshot clones.
func TestUndoSnapshotSkipsCustomElementUpgrade(t *testing.T) {
	t.Parallel()
	tp := loadPage(t, `<!DOCTYPE html>
<div id=ed contenteditable=true><x-chip>hi</x-chip></div>
<script>
window.ctors = 0;
customElements.define("x-chip", class extends HTMLElement {
	constructor() {
		super();
		window.ctors++;
	}
});
</script>`)
	wantJS(t, tp, "window.ctors", "1")
	tp.click("ed")
	tp.key("End", 0)
	tp.typeText("!")
	tp.idle()
	wantJS(t, tp, "window.ctors", "1")
	wantJS(t, tp, "document.getElementById('ed').textContent", `"hi!"`)
	// Undo still restores the original text cleanly.
	tp.key("z", mCtrl)
	tp.idle()
	wantJS(t, tp, "document.getElementById('ed').textContent", `"hi"`)
}

// TestBFCacheOversizedEntryKeepsOlderEntries verifies that a single entry
// larger than the byte budget is evicted by itself once measured without first
// evicting older smaller entries that fit in the budget.
func TestBFCacheOversizedEntryKeepsOlderEntries(t *testing.T) {
	bfSaveState(t)
	bfMeasureWait = 10 * time.Millisecond

	// /big retains ~6 MiB of reachable JS objects; /a, /b, /d are tiny.
	big := `<script>window.keep = []; for (var i = 0; i < 20000; i++) { window.keep.push({a: i, b: [i, i, i, i, i, i, i, i]}); }</script>`
	s := newBFServer(t, map[string]string{
		"/a":   `<!doctype html><title>A</title><body>a</body>`,
		"/b":   `<!doctype html><title>B</title><body>b</body>`,
		"/big": `<!doctype html><title>Big</title><body>` + big + `</body>`,
		"/d":   `<!doctype html><title>D</title><body>d</body>`,
	})
	tp := newWebPage(t)
	tp.load(s.URL + "/a")
	tp.load(s.URL + "/b")
	if n := bfLen(tp); n != 1 {
		t.Fatalf("after /b: bfLen = %d, want 1", n)
	}
	tp.load(s.URL + "/big")
	if n := bfLen(tp); n != 2 {
		t.Fatalf("after /big: bfLen = %d, want 2", n)
	}
	// Measure /a and /b live bytes; set budget above /a+/b, below /big.
	var abEst, abMeas int64
	tp.do(func(d *Doc) {
		for _, be := range d.ds.p.bf.entries {
			abEst += be.bytes
			if rt := be.ds.bfRuntime(); rt != nil {
				abMeas += bfJSBytes(rt.MeasureMemory()) + be.ds.bfHostBytes()
			} else {
				abMeas += be.bytes
			}
		}
	})
	var bigLive int64
	tp.do(func(d *Doc) {
		if rt := d.ds.bfRuntime(); rt != nil {
			bigLive = bfJSBytes(rt.MeasureMemory()) + d.ds.bfHostBytes()
		}
	})
	if bigLive <= abMeas+1<<20 {
		t.Fatalf("bigLive (%d) not much larger than abMeas (%d)", bigLive, abMeas)
	}
	otherBytes := bfProcBytes.Load() - abEst
	bfProcBudget.Store(otherBytes + abMeas + (bigLive-abMeas)/2)

	tp.load(s.URL + "/d")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		done := false
		tp.do(func(d *Doc) {
			p := d.ds.p
			if p.bf.measuring {
				return
			}
			for _, be := range p.bf.entries {
				if be.walk != nil || !be.measured {
					return
				}
			}
			done = bfProcBytes.Load() <= p.bfLimits().bytes
		})
		if done {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if got := bfLen(tp); got != 2 {
		t.Fatalf("bfLen after oversized entry = %d, want 2 (/a and /b kept, only /big evicted)", got)
	}
}

// TestBFCacheGlobalOldestEvictedAcrossTabs verifies that when the process-wide
// back/forward cache byte budget is exceeded, the globally oldest cached entry
// across tabs is evicted first, rather than always evicting from the adding tab.
func TestBFCacheGlobalOldestEvictedAcrossTabs(t *testing.T) {
	bfSaveState(t)
	bfMeasureWait = 10 * time.Millisecond

	// Each cached page retains reachable JS objects plus short-lived garbage
	// so its unmeasured estimate exceeds its measured size (guaranteeing that
	// bfEnforce sees the overflow and triggers measurement before eviction).
	hold := `<script>window.keep = []; for (var i = 0; i < 6000; i++) { window.keep.push({a: i, b: [i, i, i, i, i, i, i, i]}); } for (var j = 0; j < 20000; j++) { var g = {x: j, y: [j, j, j, j]}; }</script>`
	s := newBFServer(t, map[string]string{
		"/a1": `<!doctype html><title>A1</title><body>` + hold + `</body>`,
		"/a2": `<!doctype html><title>A2</title><body>a2</body>`,
		"/b1": `<!doctype html><title>B1</title><body>` + hold + `</body>`,
		"/b2": `<!doctype html><title>B2</title><body>` + hold + `</body>`,
		"/b3": `<!doctype html><title>B3</title><body>b3</body>`,
	})
	tp1 := newWebPage(t)
	tp2 := newWebPage(t)

	// Tab 1 caches /a1 first (oldest globally).
	tp1.load(s.URL + "/a1")
	tp1.load(s.URL + "/a2")
	if n := bfLen(tp1); n != 1 {
		t.Fatalf("tp1 bfLen = %d, want 1", n)
	}
	time.Sleep(25 * time.Millisecond)

	// Tab 2 caches /b1 second.
	tp2.load(s.URL + "/b1")
	tp2.load(s.URL + "/b2")
	if n := bfLen(tp2); n != 1 {
		t.Fatalf("tp2 bfLen = %d, want 1", n)
	}

	// Measure both existing entries so we can pick a tight budget that fits 2
	// measured entries but not 3.
	var estSum, measSum, oneMeas int64
	for _, p := range []*testPage{tp1, tp2} {
		p.do(func(d *Doc) {
			be := d.ds.p.bf.entries[0]
			estSum += be.bytes
			var m int64
			if rt := be.ds.bfRuntime(); rt != nil {
				m = bfJSBytes(rt.MeasureMemory()) + be.ds.bfHostBytes()
			} else {
				m = be.bytes
			}
			measSum += m
			if oneMeas == 0 || m < oneMeas {
				oneMeas = m
			}
		})
	}
	otherBytes := bfProcBytes.Load() - estSum
	bfProcBudget.Store(otherBytes + measSum + oneMeas/2)

	tp2.load(s.URL + "/b3")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if bfLen(tp1) == 0 && bfLen(tp2) == 2 {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("after overflow across tabs: tp1=%d tp2=%d, want tp1=0 tp2=2 (global oldest evicted)", bfLen(tp1), bfLen(tp2))
}

// TestBFCacheSiteDataClearedEvictsEagerly verifies that clearing cookies/site
// data evicts cached documents promptly across open pages without waiting for
// the 30 s timer or a Back traversal.
func TestBFCacheSiteDataClearedEvictsEagerly(t *testing.T) {
	bfSaveState(t)
	s := newBFServer(t, map[string]string{
		"/a": `<!doctype html><title>A</title><body>a</body>`,
		"/b": `<!doctype html><title>B</title><body>b</body>`,
	})
	tp := newWebPage(t)
	tp.load(s.URL + "/a")
	tp.load(s.URL + "/b")
	if n := bfLen(tp); n != 1 {
		t.Fatalf("bfLen before clear = %d, want 1", n)
	}
	bfSiteDataCleared()
	deadline := time.Now().Add(2 * time.Second)
	for bfLen(tp) != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := bfLen(tp); n != 0 {
		t.Fatalf("bfLen after bfSiteDataCleared = %d, want 0 (eager eviction)", n)
	}
}

// TestCompositorPrepaintImageArrival verifies that when images in prepainted
// bands finish decoding asynchronously after those bands were already painted
// with placeholders and committed to the compositor, the prepainted bands are
// repainted and published to the compositor (and low-res bands invalidated) so
// scrolling on the compositor shows the decoded pixels rather than stale
// placeholders.
func TestCompositorPrepaintImageArrival(t *testing.T) {
	t.Parallel()
	colors := []color.NRGBA{
		{220, 30, 30, 255},
		{30, 200, 30, 255},
		{30, 30, 220, 255},
		{220, 200, 30, 255},
		{200, 30, 220, 255},
	}
	pngs := make([][]byte, len(colors))
	for i, c := range colors {
		pngs[i] = solidPNG(t, 120, 120, c)
	}
	// Place 5 images in distinct bands (2..6) below a 300px viewport so all 5
	// are in the idle prepaint margin and exceed prepaintIdle (3).
	var body strings.Builder
	body.WriteString(`<!doctype html><html><head><style>html,body{margin:0;background:#fff}img{position:absolute;left:20px;width:120px;height:120px;display:block}</style></head><body style="height:4000px">`)
	for i := range colors {
		y := (i+2)*tileBandDev + 20
		fmt.Fprintf(&body, `<img id=im%d src="/im%d.png" style="top:%dpx">`, i, i, y)
	}
	body.WriteString(`</body></html>`)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/p" {
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(body.String()))
			return
		}
		var idx int
		if _, err := fmt.Sscanf(r.URL.Path, "/im%d.png", &idx); err == nil && idx >= 0 && idx < len(pngs) {
			w.Header().Set("Content-Type", "image/png")
			w.Write(pngs[idx])
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	fl := &frameLog{}
	tp := newWebPage(t, func(c *Config) {
		c.Width, c.Height = 400, 300
		c.OnFrame = fl.onFrame
		c.NoSmoothScroll = true
	})
	tp.load(srv.URL + "/p")
	waitCommit(t, tp)

	// Evict all 5 images and mark them decoding=true atomically while stationary
	// at y=0 so idle prepaint paints bands 2..6 as placeholders and publishes
	// them to the compositor.
	tp.do(func(d *Doc) {
		ds := d.ds
		for i := range colors {
			e := entryOf(d, fmt.Sprintf("im%d", i))
			if e == nil || e.rgba == nil {
				t.Fatalf("missing image im%d", i)
			}
			ds.evictImage(e)
			e.decoding = true
		}
		ds.p.tiles.reset()
		ds.p.comp.invalidate()
		ds.p.dirty = true
	})
	waitBands(t, tp, 2*tileBandDev, 7*tileBandDev)
	// Confirm bands 2..6 in the compositor currently show white (placeholder).
	tp.do(func(d *Doc) {
		cp := &d.ds.p.comp
		cp.mu.Lock()
		c := cp.c
		cp.mu.Unlock()
		for i := range colors {
			b := c.bands[i+2]
			if b == nil {
				t.Fatalf("band %d missing from compositor commit", i+2)
			}
			if got := b.RGBAAt(50, 50); got != (color.RGBA{255, 255, 255, 255}) {
				t.Fatalf("band %d placeholder pixel = %v, want white", i+2, got)
			}
		}
	})

	// Now all 5 images finish their async redecodes while stationary at y=0.
	tp.do(func(d *Doc) {
		ds := d.ds
		for i := range colors {
			e := entryOf(d, fmt.Sprintf("im%d", i))
			e.decoding = false
			if !ds.redecode(e, true, true) {
				t.Fatalf("redecode im%d failed", i)
			}
		}
	})

	// All 5 prepainted bands must be repainted and published to the compositor
	// with their real decoded colors (not left dirty/stale placeholders).
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		allOK := false
		tp.do(func(d *Doc) {
			cp := &d.ds.p.comp
			cp.mu.Lock()
			c := cp.c
			cp.mu.Unlock()
			if c == nil || c.noFast != "" {
				return
			}
			for i, want := range colors {
				b := c.bands[i+2]
				if b == nil || b.RGBAAt(50, 50) != rgbaOf(want) {
					return
				}
			}
			allOK = true
		})
		if allOK {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	tp.do(func(d *Doc) {
		cp := &d.ds.p.comp
		cp.mu.Lock()
		c := cp.c
		cp.mu.Unlock()
		for i, want := range colors {
			var got color.RGBA
			has := false
			if c != nil && c.bands[i+2] != nil {
				has = true
				got = c.bands[i+2].RGBAAt(50, 50)
			}
			if !has || got != rgbaOf(want) {
				t.Errorf("band %d: present=%v pixel=%v want=%v", i+2, has, got, rgbaOf(want))
			}
		}
	})
}

// TestCaretBrowsingMacKeysAndPageUpDown verifies macOS platform key bindings
// (Option+arrows by word, Cmd+arrows to line/doc edges, Ctrl+arrows ignored)
// and PageUp/PageDown movement in caret browsing.
func TestCaretBrowsingMacKeysAndPageUpDown(t *testing.T) {
	t.Parallel()
	t.Run("mac-bindings", func(t *testing.T) {
		tp := loadPage(t, `<p id=a>Hello world</p><p id=b>Second line</p><p id=c>end</p>`)
		setKeymap(tp, keymapMac)
		enableCaret(tp)
		if got := caretState(tp); got != "Hello world@0" {
			t.Fatalf("initial caret %s", got)
		}
		// Ctrl+Right must NOT move by word on macOS.
		tp.key("ArrowRight", mCtrl)
		if got := caretState(tp); got != "Hello world@0" {
			t.Fatalf("ctrl+right on mac moved caret to %s", got)
		}
		// Option+Right moves by word on macOS.
		tp.key("ArrowRight", mOpt)
		if got := caretState(tp); got != "Hello world@5" {
			t.Fatalf("opt+right on mac: %s, want Hello world@5", got)
		}
		// Cmd+Right moves to line end.
		tp.key("ArrowRight", mCmd)
		if got := caretState(tp); got != "Hello world@11" {
			t.Fatalf("cmd+right on mac: %s, want Hello world@11", got)
		}
		// Cmd+Left moves to line start.
		tp.key("ArrowLeft", mCmd)
		if got := caretState(tp); got != "Hello world@0" {
			t.Fatalf("cmd+left on mac: %s, want Hello world@0", got)
		}
		// Cmd+Down moves to document end.
		tp.key("ArrowDown", mCmd)
		if got := caretState(tp); got != "end@3" {
			t.Fatalf("cmd+down on mac: %s, want end@3", got)
		}
		// Cmd+Up moves to document start.
		tp.key("ArrowUp", mCmd)
		if got := caretState(tp); got != "Hello world@0" {
			t.Fatalf("cmd+up on mac: %s, want Hello world@0", got)
		}
		// Shift+Option+Right extends selection by word.
		tp.key("ArrowRight", mOpt|mShift)
		wantJS(t, tp, "String(getSelection())", `"Hello"`)
	})

	t.Run("page-up-down", func(t *testing.T) {
		var b strings.Builder
		b.WriteString(`<!doctype html><style>body{margin:0}p{margin:0;height:40px;line-height:40px}</style>`)
		for i := 0; i < 40; i++ {
			fmt.Fprintf(&b, `<p id=p%d>Line %02d text</p>`, i, i)
		}
		tp := loadPage(t, b.String())
		enableCaret(tp)
		if got := caretState(tp); got != "Line 00 text@0" {
			t.Fatalf("initial caret %s", got)
		}
		tp.key("PageDown", 0)
		gotDown := caretState(tp)
		if gotDown == "Line 00 text@0" || !strings.HasPrefix(gotDown, "Line ") {
			t.Fatalf("PageDown did not move caret: %s", gotDown)
		}
		// PageUp moves back toward the top; a second PageUp reaches Line 00.
		tp.key("PageUp", 0)
		gotUp := caretState(tp)
		if gotUp >= gotDown {
			t.Fatalf("PageUp did not move caret up: from %s to %s", gotDown, gotUp)
		}
		tp.key("PageUp", 0)
		if got := caretState(tp); got != "Line 00 text@0" {
			t.Fatalf("second PageUp = %s, want Line 00 text@0", got)
		}
		// Shift+PageDown extends selection.
		tp.key("PageDown", mShift)
		if sel := evalJS(tp, "String(getSelection()).length > 20"); sel != "true" {
			t.Fatalf("Shift+PageDown did not extend selection: %s", sel)
		}
	})
}

// TestSessionHistoryPersistsTitlesWithoutProfile verifies that each session
// history entry retains its document title after navigating away, even without
// a profile history store (private windows).
func TestSessionHistoryPersistsTitlesWithoutProfile(t *testing.T) {
	t.Parallel()
	s := newServer(t, map[string]string{
		"/a": `<!doctype html><title>Alpha</title><body>a</body>`,
		"/b": `<!doctype html><title>Beta</title><body>b</body>`,
	})
	tp := newTestPage(t, false) // no profile
	tp.load(s.URL + "/a")
	tp.idle()
	tp.load(s.URL + "/b")
	tp.idle()
	entries, cur := tp.SessionHistoryNow()
	if len(entries) != 2 || cur != 1 {
		t.Fatalf("session history %+v cur %d", entries, cur)
	}
	if entries[0].Title != "Alpha" || entries[1].Title != "Beta" {
		t.Fatalf("titles = [%q, %q], want [\"Alpha\", \"Beta\"]", entries[0].Title, entries[1].Title)
	}
}

// TestMemoryPressureExported verifies that MemoryPressure reports true when
// decoded image bytes exceed 3/4 of the process image budget.
func TestMemoryPressureExported(t *testing.T) {
	oldBudget := procImageBudget.Load()
	oldBytes := procImageBytes.Load()
	t.Cleanup(func() {
		procImageBudget.Store(oldBudget)
		procImageBytes.Store(oldBytes)
	})
	procImageBudget.Store(1000)
	procImageBytes.Store(0)
	if MemoryPressure() && oldBytes == 0 {
		// Heap pressure may be active only if GOMEMLIMIT is hit; ensure high
		// image bytes always triggers true.
		t.Log("heap pressure already active")
	}
	procImageBytes.Store(800)
	if !MemoryPressure() {
		t.Fatalf("MemoryPressure() = false with procImageBytes=800 > 3/4 of procImageBudget=1000")
	}
}

// TestNavigateRestoreWithoutJS verifies that Page.NavigateRestore restores the
// saved scroll offset natively when JavaScript is disabled.
func TestNavigateRestoreWithoutJS(t *testing.T) {
	t.Parallel()
	s := newServer(t, map[string]string{
		"/tall": `<!doctype html><html><body style="margin:0;height:3000px"><div style="height:3000px">tall</div></body></html>`,
	})
	tp := newTestPage(t, false) // ScriptingEnabled == false
	tp.NavigateRestore(s.URL+"/tall", 0, 900)
	tp.waitFor("restored scroll without JS", func(d *Doc) bool {
		if !d.Loaded() {
			return false
		}
		_, y := d.Scroll()
		return y >= 850
	})
}
