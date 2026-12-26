package webapi_test

import (
	"strings"
	"sync"
	"testing"
	"time"

	"browser/webapi"
	"browser/webapi/webapitest"
)

// mutableNavTimingHost simulates engine/streamparse.go updating
// Fetch.ResponseEnd (and sizes) after NewWindow has already run.
type mutableNavTimingHost struct {
	*webapitest.Host
	mu sync.Mutex
	nt webapi.NavigationTiming
}

func (h *mutableNavTimingHost) NavigationTiming() (webapi.NavigationTiming, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.nt, true
}

func TestStreamedNavigationTimingResponseEnd(t *testing.T) {
	e := newEnv(t, ``)
	origin := e.Clock.Add(-500 * time.Millisecond)
	ms := func(d int) time.Time { return origin.Add(time.Duration(d) * time.Millisecond) }

	// Case 1: responseEnd starts at header time (40 ms), then the streamed
	// body finishes at 120 ms with final sizes.
	h := &mutableNavTimingHost{
		Host: e.Host,
		nt: webapi.NavigationTiming{
			Type:  "navigate",
			Start: origin,
			Fetch: webapi.ResourceTiming{
				StartTime:      ms(10),
				FetchStart:     ms(10),
				RequestStart:   ms(20),
				ResponseStart:  ms(40),
				ResponseEnd:    ms(40),
				ResponseStatus: 200,
				ContentType:    "text/html",
			},
		},
	}
	w := webapi.NewWindow(h, webapi.Options{})
	defer w.Close()

	ev := func(src string) string {
		t.Helper()
		v, err := w.Eval(src)
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		s, _ := w.Runtime().ToString(v)
		return s
	}
	if got := ev(`performance.getEntriesByType('navigation')[0].responseEnd`); got != "40" {
		t.Fatalf("initial responseEnd = %q, want 40", got)
	}

	// Stream finishes at 120 ms.
	h.mu.Lock()
	h.nt.Fetch.ResponseEnd = ms(120)
	h.nt.Fetch.TransferSize = 2300
	h.nt.Fetch.EncodedBodySize = 2000
	h.nt.Fetch.DecodedBodySize = 4096
	h.mu.Unlock()

	checks := [][2]string{
		{`performance.getEntriesByType('navigation')[0].responseEnd`, "120"},
		{`performance.getEntriesByType('navigation')[0].toJSON().responseEnd`, "120"},
		{`(() => { const n = performance.getEntriesByType('navigation')[0]; return [n.responseStart, n.responseEnd, n.transferSize, n.encodedBodySize, n.decodedBodySize].join(); })()`, "40,120,2300,2000,4096"},
		{`performance.timing.responseEnd - performance.timing.navigationStart`, "120"},
		{`performance.timing.toJSON().responseEnd - performance.timing.navigationStart`, "120"},
		{`performance.measure('body', 'responseStart', 'responseEnd').duration`, "80"},
	}
	for _, tc := range checks {
		if got := ev(tc[0]); got != tc[1] {
			t.Errorf("%s:\n got %q\nwant %q", tc[0], got, tc[1])
		}
	}

	// Case 2: responseEnd initially zero while responseStart is set (40 ms).
	// responseStart must not be clamped down to startTime, and a later update
	// observed through NavigationTimingHost sets responseEnd cleanly.
	e2 := newEnv(t, ``)
	h2 := &mutableNavTimingHost{
		Host: e2.Host,
		nt: webapi.NavigationTiming{
			Type:  "navigate",
			Start: origin,
			Fetch: webapi.ResourceTiming{
				StartTime:      ms(10),
				FetchStart:     ms(10),
				RequestStart:   ms(20),
				ResponseStart:  ms(40),
				ResponseStatus: 200,
			},
		},
	}
	w2 := webapi.NewWindow(h2, webapi.Options{})
	defer w2.Close()
	ev2 := func(src string) string {
		t.Helper()
		v, err := w2.Eval(src)
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		s, _ := w2.Runtime().ToString(v)
		return s
	}
	if got := ev2(`performance.getEntriesByType('navigation')[0].responseStart`); got != "40" {
		t.Errorf("zero-responseEnd responseStart = %q, want 40", got)
	}
	h2.mu.Lock()
	h2.nt.Fetch.ResponseEnd = ms(95)
	h2.mu.Unlock()
	if got := ev2(`performance.getEntriesByType('navigation')[0].responseEnd`); got != "95" {
		t.Errorf("updated zero-responseEnd = %q, want 95", got)
	}
}

func TestWorkerLocks(t *testing.T) {
	s := newWorkerServer(t, map[string]string{
		"/locks.js": js + "\n" + `
(async () => {
  const shape = [typeof navigator.locks, typeof Lock, typeof LockManager, String(navigator.locks)].join(':');
  postMessage('shape:' + shape);
  // While window holds 'res', ifAvailable gets null.
  const avail = await navigator.locks.request('res', {ifAvailable: true}, l => l === null ? 'null' : l.name);
  postMessage('avail:' + avail);
  // Queue behind window's lock; once granted, hold 'wlock' until told or terminated.
  await navigator.locks.request('res', async (lock) => {
    postMessage('got:' + lock.name + ':' + lock.mode);
  });
  await navigator.locks.request('wlock', () => new Promise(() => {
    postMessage('holding-wlock');
  }));
})();
`,
	})
	e := workerEnv(t, s)
	e.Run(`
	  var log = [], releaseWin;
	  navigator.locks.request('res', () => new Promise(r => {
	    releaseWin = r;
	    window.w = new Worker('/locks.js');
	    w.onmessage = (ev) => {
	      log.push(ev.data);
	      if (ev.data === 'avail:null') releaseWin();
	    };
	  }));
	`)
	got := waitLog(t, e, 4)
	want := "shape:object:function:function:[object LockManager],avail:null,got:res:exclusive,holding-wlock"
	if got != want {
		t.Fatalf("worker locks:\n got %q\nwant %q", got, want)
	}
	// Terminating the worker must release 'wlock' so the window acquires it.
	e.Run(`
	  var winGot = false;
	  navigator.locks.request('wlock', () => { winGot = true; });
	  w.terminate();
	`)
	if !e.WaitJS(5*time.Second, `winGot === true`) {
		t.Fatalf("window did not acquire wlock after worker.terminate()")
	}
	// Opaque data: worker gets SecurityError on navigator.locks.request.
	e.Run(`
	  var dataErr = '';
	  var dw = new Worker('data:text/javascript,' + encodeURIComponent(
	    "navigator.locks.request('x', () => {}).catch(e => postMessage(e.name))"
	  ));
	  dw.onmessage = (ev) => { dataErr = ev.data; };
	`)
	if !e.WaitJS(5*time.Second, `dataErr !== ''`) {
		t.Fatalf("data worker did not respond; console=%s", e.ConsoleText())
	}
	e.Expect(`dataErr`, "SecurityError")
}

func TestWorkerFileReaderSyncFileListFonts(t *testing.T) {
	s := newWorkerServer(t, map[string]string{
		"/globals.js": js + "\n" + `
onmessage = async (e) => {
  const out = [];
  // FileReaderSync
  out.push('frs:' + typeof FileReaderSync);
  const frs = new FileReaderSync();
  const b = new Blob(['\uFEFFhello \u00e9'], {type: 'text/plain;charset=utf-8'});
  out.push('txt:' + frs.readAsText(b));
  out.push('lat1:' + frs.readAsText(new Blob([new Uint8Array([0xe9])]), 'iso-8859-1'));
  out.push('bin:' + frs.readAsBinaryString(new Blob(['AB'])));
  out.push('ab:' + new Uint8Array(frs.readAsArrayBuffer(new Blob(['hi']))).join(','));
  out.push('url:' + frs.readAsDataURL(new Blob(['hi'], {type: 'text/plain'})));
  let bad = '';
  try { frs.readAsText(123); } catch (err) { bad = err.name; }
  out.push('bad:' + bad);

  // FileList received via postMessage
  const fl = e.data;
  out.push('fl:' + typeof FileList + ':' + (fl instanceof FileList) + ':' + fl.length + ':' +
    fl.item(0).name + ':' + fl[1].name + ':' + [...fl].map(f => f.name).join('/') + ':' +
    frs.readAsText(fl[0]));

  // FontFace / FontFaceSet / self.fonts
  out.push('ff:' + typeof FontFace + ':' + typeof FontFaceSet + ':' + typeof FontFaceSetLoadEvent + ':' +
    (self.fonts instanceof FontFaceSet) + ':' + (self.fonts === self.fonts));
  const ready = await self.fonts.ready;
  const f = new FontFace('TestW', new Uint8Array([1, 2, 3]).buffer);
  self.fonts.add(f);
  const hasBefore = self.fonts.has(f);
  const sizeBefore = self.fonts.size;
  const status = f.status;
  self.fonts.delete(f);
  out.push('fonts:' + (ready === self.fonts) + ':' + hasBefore + ':' + sizeBefore + ':' + status + ':' + self.fonts.size);

  // FontFaceSetLoadEvent with primitive elements must throw TypeError, not panic.
  let primErr = '';
  try { new FontFaceSetLoadEvent('loading', {fontfaces: [123]}); } catch (err) { primErr = err.name; }
  let nullErr = '';
  try { new FontFaceSetLoadEvent('loading', {fontfaces: [null]}); } catch (err) { nullErr = err.name; }
  out.push('ffev:' + primErr + ':' + nullErr);

  postMessage(out.join('|'));
};
`,
	})
	e := workerEnv(t, s)
	// FileReaderSync must NOT be exposed on Window.
	e.Expect(`typeof FileReaderSync`, "undefined")
	// FontFaceSetLoadEvent primitive element must throw TypeError on Window too.
	e.Expect(`(() => { try { new FontFaceSetLoadEvent('loading', {fontfaces: [42]}); return 'ok'; } catch (e) { return e.name; } })()`, "TypeError")
	e.Expect(`(() => { try { new FontFaceSetLoadEvent('loading', {fontfaces: [null]}); return 'ok'; } catch (e) { return e.name; } })()`, "TypeError")

	// Prepare an <input type=file> with two files to post its FileList to the worker.
	e.Run(`var inp = document.createElement('input'); inp.type = 'file'; document.body.appendChild(inp);`)
	inp, _ := e.Host.Doc.QuerySelector("input")
	if err := webapi.SetInputFiles(inp, []webapi.FormFile{
		{Name: "a.txt", Type: "text/plain", Data: []byte("alpha")},
		{Name: "b.txt", Type: "text/plain", Data: []byte("beta")},
	}); err != nil {
		t.Fatal(err)
	}
	// FileList structuredClone in the Window must preserve files and metadata.
	e.Expect(`(() => { const cl = structuredClone(inp.files); return [cl instanceof FileList, cl.length, cl[0].name, cl[1].name].join(':'); })()`, "true:2:a.txt:b.txt")
	e.Run(`
	  var log = [];
	  var w = new Worker('/globals.js');
	  w.onmessage = (ev) => log.push(ev.data);
	  w.onerror = (ev) => log.push('ERR:' + ev.message);
	  w.postMessage(inp.files);
	`)
	got := waitLog(t, e, 1)
	want := strings.Join([]string{
		"frs:function",
		"txt:hello \u00e9",
		"lat1:\u00e9",
		"bin:AB",
		"ab:104,105",
		"url:data:text/plain;base64,aGk=",
		"bad:TypeError",
		"fl:function:true:2:a.txt:b.txt:a.txt/b.txt:alpha",
		"ff:function:function:function:true:true",
		"fonts:true:true:1:error:0",
		"ffev:TypeError:TypeError",
	}, "|")
	if got != want {
		t.Fatalf("worker globals:\n got %q\nwant %q", got, want)
	}
}

func TestServiceWorkerGlobalsNoFileReaderSync(t *testing.T) {
	s := newSWSite(t, `addEventListener("message", e => {
  e.source.postMessage([
    typeof FileReaderSync,
    typeof FileList,
    typeof navigator.locks,
    typeof FontFace,
    self.fonts instanceof FontFaceSet,
  ].join(":"));
});`)
	e := s.page(t, "/page.html")
	swRun(t, e, swActivate+`
	  const r = await navigator.serviceWorker.register("/sw.js");
	  await waitActive(r.installing);
	  const msg = new Promise(res => navigator.serviceWorker.onmessage = e => res(e.data));
	  r.active.postMessage("check");
	  log.push(await msg);
	`, "undefined:function:object:function:true")
}

func TestCrossRealmPureDataBrandChecks(t *testing.T) {
	p, _ := newFramePair(t)
	p.Run(`var W = frames[0], d = document.querySelector('iframe').contentDocument;`)

	// DOMMatrix across realms
	p.Expect(`(() => {
		const m = new W.DOMMatrix([2, 0, 0, 3, 10, 20]);
		const pt = new DOMPoint(1, 2).matrixTransform(m);
		const m2 = new DOMMatrix().multiply(m);
		const m3 = new DOMMatrix([1, 0, 0, 1, 5, 0]);
		m3.multiplySelf(m);
		const m4 = new DOMMatrix([1, 0, 0, 1, 5, 0]);
		m4.preMultiplySelf(m);
		const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
		const tr = svg.createSVGTransformFromMatrix(m);
		return [pt.x, pt.y, m2.a, m2.e, m3.e, m4.e, tr.matrix.a, tr.matrix.f].join();
	})()`, "12,26,2,10,15,20,2,20")

	// Path2D across realms
	p.Expect(`(() => {
		const fp = new W.Path2D();
		fp.rect(0, 0, 20, 20);
		const copy = new Path2D(fp);
		const added = new Path2D();
		added.addPath(fp);
		const cv = document.createElement('canvas');
		cv.width = 40; cv.height = 40;
		const ctx = cv.getContext('2d');
		ctx.fillStyle = '#00ff00';
		ctx.fill(fp);
		ctx.stroke(fp);
		const hit = ctx.isPointInPath(fp, 10, 10);
		const hitCopy = ctx.isPointInPath(copy, 10, 10);
		const hitAdded = ctx.isPointInPath(added, 10, 10);
		const strokeHit = ctx.isPointInStroke(fp, 0, 10);
		ctx.save();
		ctx.clip(fp);
		ctx.restore();
		const px = ctx.getImageData(10, 10, 1, 1).data;
		return [hit, hitCopy, hitAdded, strokeHit, px[1] > 200].join();
	})()`, "true,true,true,true,true")

	// Range and StaticRange across realms, including CSS.highlights.highlightsFromPoint.
	p.Expect(`(() => {
		const pEl = document.createElement('p');
		pEl.textContent = 'hello world';
		document.body.appendChild(pEl);
		const t = pEl.firstChild;
		const rLocal = document.createRange();
		rLocal.setStart(t, 0); rLocal.setEnd(t, 5);
		const rForeign = W.document.createRange();
		rForeign.setStart(t, 0); rForeign.setEnd(t, 5);
		const rForeignCmp = W.document.createRange();
		rForeignCmp.setStart(t, 2); rForeignCmp.setEnd(t, 8);
		const cmp = rLocal.compareBoundaryPoints(Range.START_TO_START, rForeignCmp);
		const sel = getSelection();
		sel.removeAllRanges();
		sel.addRange(rForeignCmp);
		const selText = sel.toString();
		sel.removeRange(rForeignCmp);
		const afterRm = sel.rangeCount;
		const srForeign = new W.StaticRange({startContainer: t, startOffset: 0, endContainer: t, endOffset: 5});
		const hl = new Highlight(rForeign, srForeign);
		CSS.highlights.set('foreign', hl);
		const b = rLocal.getBoundingClientRect();
		if (!b.width) return 'nolayout';
		const hits = CSS.highlights.highlightsFromPoint(b.x + 1, b.y + 1);
		const hitOK = hits.length === 1 && hits[0].highlight === hl &&
			hits[0].ranges.length === 2 &&
			hits[0].ranges[0] === rForeign && hits[0].ranges[1] === srForeign;
		return [cmp, selText, afterRm, hl.size, hl.has(rForeign), hl.has(srForeign), hitOK].join();
	})()`, "-1,llo wo,0,2,true,true,true")
	hs := p.W.Highlights()
	if len(hs) != 1 || hs[0].Name != "foreign" || len(hs[0].Ranges) != 2 {
		t.Fatalf("Window.Highlights() = %+v, want 1 highlight with 2 cross-realm ranges", hs)
	}
}

func TestFileListCloneBytesCap(t *testing.T) {
	if got, want := webapi.ClonedFileListBytesForTest(2, 100), 2*(100+64); got != want {
		t.Fatalf("small cloneBytes = %d, want %d", got, want)
	}
	// 600 references to a 4 MiB buffer (~2.4 GiB logical) would overflow
	// signed 32-bit int without saturation; cloneBytes must cap at
	// maxCloneBytes + 1 (512 MiB + 1).
	const wantCap = (512 << 20) + 1
	if got := webapi.ClonedFileListBytesForTest(600, 4<<20); got != wantCap {
		t.Fatalf("oversized cloneBytes = %d, want %d", got, wantCap)
	}
}

func TestCanvasCaptureStreamSurfaceGeneration(t *testing.T) {
	e, lh := newLiveEnv(t, `<canvas width=32 height=16></canvas>`)
	e.Run(`
		window.cv = document.querySelector('canvas');
		window.ctx = cv.getContext('2d');
		ctx.fillStyle = '#00ff00';
		ctx.fillRect(0, 0, 32, 16);
		window.cs = cv.captureStream();
		__streams.push(cs);
		window.ct = cs.getVideoTracks()[0];
		window.v = document.createElement('video');
		document.body.append(v);
		v.muted = true;
		v.srcObject = cs;
		v.play();
	`)
	cvNode, _ := e.Doc.QuerySelector("canvas")
	gen1, ok := webapi.SurfaceGenForTest(e.W, cvNode)
	if !ok || gen1 == 0 {
		t.Fatalf("expected non-zero surface generation after fillRect, got gen=%d ok=%v", gen1, ok)
	}
	// First frame arrives.
	got := e.Wait(3*time.Second, func() bool {
		e.Advance(20 * time.Millisecond)
		return frameOf(e, "video") != nil
	})
	skipWithoutHooks(t, e)
	if !got {
		t.Fatal("initial frame not delivered")
	}
	img1 := frameOf(e, "video")
	_, g1, b1, _ := img1.At(8, 8).RGBA()
	if g1>>8 < 200 || b1>>8 > 60 {
		t.Fatalf("initial pixel not green: g=%d b=%d", g1>>8, b1>>8)
	}
	// Advancing without drawing must not bump gen or deliver extra frames,
	// even if raw bitmap pixels are poked without going through the API
	// (proving captureCanvasFrame checks surface.gen rather than bytes.Equal).
	framesBefore := lh.frames
	if bm := e.W.CanvasBitmap(cvNode); bm != nil && len(bm.Pix) >= 4 {
		bm.Pix[0] ^= 0xff
	}
	for range 5 {
		e.Advance(20 * time.Millisecond)
		e.RunTasks()
	}
	if lh.frames != framesBefore {
		t.Fatalf("captureCanvasFrame delivered %d extra frames without a generation bump", lh.frames-framesBefore)
	}
	// Draw blue; gen bumps and the next tick must deliver a blue frame.
	e.Run(`ctx.fillStyle = '#0000ff'; ctx.fillRect(0, 0, 32, 16);`)
	gen2, _ := webapi.SurfaceGenForTest(e.W, cvNode)
	if gen2 <= gen1 {
		t.Fatalf("surface generation did not advance on fillRect: %d -> %d", gen1, gen2)
	}
	gotBlue := e.Wait(3*time.Second, func() bool {
		e.Advance(20 * time.Millisecond)
		img := frameOf(e, "video")
		if img == nil {
			return false
		}
		_, g, b, _ := img.At(8, 8).RGBA()
		return b>>8 > 200 && g>>8 < 60
	})
	if !gotBlue {
		t.Fatal("updated blue frame not delivered after fillRect")
	}
	// Resize clears the canvas; gen bumps and new dimensions must be delivered.
	e.Run(`cv.width = 48; cv.height = 24;`)
	gen3, _ := webapi.SurfaceGenForTest(e.W, cvNode)
	if gen3 <= gen2 {
		t.Fatalf("surface generation did not advance on resize: %d -> %d", gen2, gen3)
	}
	e.Run(`ctx.fillStyle = '#ff0000'; ctx.fillRect(0, 0, 48, 24);`)
	gotResized := e.Wait(3*time.Second, func() bool {
		e.Advance(20 * time.Millisecond)
		img := frameOf(e, "video")
		return img != nil && img.Bounds().Dx() == 48 && img.Bounds().Dy() == 24
	})
	if !gotResized {
		t.Fatal("resized frame not delivered")
	}
	noErrors(t, e)
}
