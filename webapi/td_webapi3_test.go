package webapi_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"browser/netload"
	"browser/webapi"
	"browser/webapi/webapitest"
)

// TestRTCErrorDOMExceptionInheritanceAndClone verifies that RTCError inherits
// name/message/code from DOMException.prototype instead of shadowing them on
// RTCError.prototype, and that structuredClone works on RTCError.
func TestRTCErrorDOMExceptionInheritanceAndClone(t *testing.T) {
	env, _, msg := rtcVnetEnv()
	if msg != "" {
		t.Fatal(msg)
	}
	e := webapitest.New(t, "<body></body>", webapitest.Options{
		URL:      "https://example.test/",
		WrapHost: func(h *webapitest.Host) webapi.Host { return rtcHost{Host: h, env: env} },
	})
	e.W.InstallRTCForTest()

	e.Expect(`Object.getOwnPropertyDescriptor(RTCError.prototype, 'name') === undefined`, "true")
	e.Expect(`Object.getOwnPropertyDescriptor(RTCError.prototype, 'message') === undefined`, "true")
	e.Expect(`Object.getOwnPropertyDescriptor(RTCError.prototype, 'code') === undefined`, "true")
	e.Run(`var err = new RTCError({errorDetail: 'sctp-failure', sctpCauseCode: 7}, 'boom');`)
	e.Expect(`Object.getOwnPropertyDescriptor(DOMException.prototype, 'name').get.call(err)`, "OperationError")
	e.Expect(`Object.getOwnPropertyDescriptor(DOMException.prototype, 'message').get.call(err)`, "boom")
	e.Expect(`Object.getOwnPropertyDescriptor(DOMException.prototype, 'code').get.call(err)`, "0")
	e.Expect(`var cl = structuredClone(err); [cl instanceof DOMException, cl.name, cl.message].join(',')`, "true,OperationError,boom")
}

// TestServiceWorkerCrossOriginIsolatedFromCOEP verifies that a service worker's
// crossOriginIsolated capability and SharedArrayBuffer exposure follow its own
// script response's Cross-Origin-Embedder-Policy header.
func TestServiceWorkerCrossOriginIsolatedFromCOEP(t *testing.T) {
	run := func(coep, want string) {
		t.Helper()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/sw.js" {
				w.Header().Set("Content-Type", "text/javascript")
				if coep != "" {
					w.Header().Set("Cross-Origin-Embedder-Policy", coep)
				}
				w.Write([]byte(`
self.addEventListener("activate", e => e.waitUntil(clients.claim()));
self.addEventListener("message", e => {
  let sabLen = -1;
  if (typeof SharedArrayBuffer === "function") {
    sabLen = new SharedArrayBuffer(16).byteLength;
  }
  e.source.postMessage([self.crossOriginIsolated, typeof SharedArrayBuffer, sabLen].join(","));
});
`))
				return
			}
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte("<!doctype html><body></body>"))
		}))
		t.Cleanup(srv.Close)
		ld := netload.NewLoader()
		reg := webapi.NewSWRegistry(webapi.SWConfig{Loader: ld, Fonts: webapitest.Fonts(),
			Console: func(_ webapi.SWKey, level, msg string) { t.Logf("sw console %s: %s", level, msg) }})
		t.Cleanup(reg.Close)
		u, _ := url.Parse(srv.URL + "/page.html")
		key := webapi.SWKey{TopSite: "http://127.0.0.1", Origin: "http://" + u.Host}
		cli := reg.NewClient(webapi.SWClientInit{Key: key, URL: u, Secure: true})
		e := webapitest.New(t, "<!doctype html><body></body>", webapitest.Options{
			URL:    u.String(),
			Loader: ld,
			Window: webapi.Options{ServiceWorkers: reg, ServiceWorkerClient: cli},
		})
		t.Cleanup(e.W.Close)
		swRun(t, e, swActivate+`
		  const r = await navigator.serviceWorker.register("/sw.js");
		  const w = r.installing || r.waiting || r.active;
		  await waitActive(w);
		  const reply = new Promise(res => navigator.serviceWorker.onmessage = ev => res(ev.data));
		  w.postMessage("ping");
		  log.push(await reply);
		`, want)
	}

	run("require-corp", "true,function,16")
	run("credentialless", "true,function,16")
	run("", "false,undefined,-1")
}

// storageFreezeHost wraps webapitest.Host to implement StorageEventHost so tests
// can deliver storage changes before/after SetFrozen while deferring queued tasks.
type storageFreezeHost struct {
	*webapitest.Host
	mu      sync.Mutex
	deliver func(webapi.StorageChange)
	deferQ  bool
	held    []func()
}

func (h *storageFreezeHost) WatchStorage(session bool, deliver func(webapi.StorageChange)) (func(webapi.StorageChange), func(), bool) {
	if !session {
		h.mu.Lock()
		h.deliver = deliver
		h.mu.Unlock()
	}
	return func(webapi.StorageChange) {}, func() {}, true
}

func (h *storageFreezeHost) PostTask(source string, fn func()) {
	h.mu.Lock()
	if h.deferQ && source == "storage" {
		h.held = append(h.held, fn)
		h.mu.Unlock()
		return
	}
	h.mu.Unlock()
	h.Host.PostTask(source, fn)
}

func (h *storageFreezeHost) flushHeld() {
	h.mu.Lock()
	fns := h.held
	h.held = nil
	h.deferQ = false
	h.mu.Unlock()
	for _, fn := range fns {
		h.Host.PostTask("storage", fn)
	}
}

// TestStorageEventDroppedWhenQueuedBeforeFreeze verifies that a storage event
// queued right before a window enters the back/forward cache (SetFrozen(true))
// is dropped when the task later runs after restore (SetFrozen(false)).
func TestStorageEventDroppedWhenQueuedBeforeFreeze(t *testing.T) {
	var sh *storageFreezeHost
	e := webapitest.New(t, "<body></body>", webapitest.Options{
		URL: "https://example.test/",
		WrapHost: func(h *webapitest.Host) webapi.Host {
			sh = &storageFreezeHost{Host: h}
			return sh
		},
	})
	e.Run(`var seen = []; window.addEventListener('storage', ev => seen.push(ev.key + '=' + ev.newValue));`)
	sh.mu.Lock()
	deliver := sh.deliver
	sh.deferQ = true // hold the queued storage task like a busy/freezing engine queue
	sh.mu.Unlock()
	if deliver == nil {
		t.Fatal("WatchStorage was not subscribed")
	}

	// Queue a storage event right before freezing.
	deliver(webapi.StorageChange{Key: "before", NewValue: "1", OldNull: true, URL: "https://example.test/other"})
	e.W.SetFrozen(true)
	// Restore from bfcache and flush the task that was queued before freeze.
	e.W.SetFrozen(false)
	sh.flushHeld()
	e.RunTasks()

	if got := e.String("seen.join(',')"); got != "" {
		t.Fatalf("storage event queued before freeze fired after restore: got %q, want \"\"", got)
	}

	// Events delivered after restore must still fire normally.
	deliver(webapi.StorageChange{Key: "after", NewValue: "2", OldNull: true, URL: "https://example.test/other"})
	e.RunTasks()
	e.Expect("seen.join(',')", "after=2")
}

// TestWebGLUnpackColorSpaceDisplayP3Canvas verifies that uploading a 2D
// HTMLCanvasElement, 2D OffscreenCanvas, or WebGL canvas configured with
// display-p3 converts from Display P3 to the destination unpackColorSpace.
func TestWebGLUnpackColorSpaceDisplayP3Canvas(t *testing.T) {
	e := webapitest.New(t, `<canvas id=dst width=1 height=1></canvas><canvas id=src2d width=1 height=1></canvas><canvas id=srcgl width=1 height=1></canvas>`)
	e.Run(`
	  var gl = document.getElementById('dst').getContext('webgl');
	  gl.bindTexture(gl.TEXTURE_2D, gl.createTexture());
	  var fb = gl.createFramebuffer();
	  gl.bindFramebuffer(gl.FRAMEBUFFER, fb);
	  gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.TEXTURE_2D, gl.getParameter(gl.TEXTURE_BINDING_2D), 0);
	  function uploadAndRead(src) {
	    gl.unpackColorSpace = 'srgb';
	    gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, gl.RGBA, gl.UNSIGNED_BYTE, src);
	    var out = new Uint8Array(4);
	    gl.readPixels(0, 0, 1, 1, gl.RGBA, gl.UNSIGNED_BYTE, out);
	    return Array.from(out);
	  }

	  // 2D HTMLCanvasElement in display-p3 with sRGB-green encoded in P3 (117, 251, 76)
	  var c2d = document.getElementById('src2d');
	  var ctx2d = c2d.getContext('2d', {colorSpace: 'display-p3'});
	  ctx2d.fillStyle = 'rgb(117, 251, 76)';
	  ctx2d.fillRect(0, 0, 1, 1);
	  var p2d = uploadAndRead(c2d);

	  // 2D OffscreenCanvas in display-p3
	  var oc = new OffscreenCanvas(1, 1);
	  var octx = oc.getContext('2d', {colorSpace: 'display-p3'});
	  octx.fillStyle = 'rgb(117, 251, 76)';
	  octx.fillRect(0, 0, 1, 1);
	  var poc = uploadAndRead(oc);

	  // WebGL source canvas with drawingBufferColorSpace = 'display-p3'
	  var cgl = document.getElementById('srcgl');
	  var sgl = cgl.getContext('webgl', {preserveDrawingBuffer: true});
	  sgl.drawingBufferColorSpace = 'display-p3';
	  sgl.clearColor(117/255, 251/255, 76/255, 1);
	  sgl.clear(sgl.COLOR_BUFFER_BIT);
	  var pgl = uploadAndRead(cgl);
	`)
	// Converting P3(117, 251, 76) -> sRGB yields approximately (0, 255, 0, 255).
	// Without the fix, it stays (117, 251, 76, 255).
	e.Expect(`p2d[0] < 4 && p2d[1] > 251 && p2d[2] < 4 && p2d[3] === 255`, "true")
	e.Expect(`poc[0] < 4 && poc[1] > 251 && poc[2] < 4 && poc[3] === 255`, "true")
	e.Expect(`pgl[0] < 4 && pgl[1] > 251 && pgl[2] < 4 && pgl[3] === 255`, "true")
}

// TestWebGLGetContextNonObjectOptions verifies that getContext('webgl'|'webgl2', opts)
// ignores non-object options arguments per HTML/WebGL specs, matching 2d and
// bitmaprenderer, while still validating dictionary members on objects.
func TestWebGLGetContextNonObjectOptions(t *testing.T) {
	e := webapitest.New(t, `<body></body>`)
	e.Expect(`document.createElement('canvas').getContext('webgl', 42) instanceof WebGLRenderingContext`, "true")
	e.Expect(`document.createElement('canvas').getContext('webgl2', 'str') instanceof WebGL2RenderingContext`, "true")
	e.Expect(`document.createElement('canvas').getContext('webgl', true) instanceof WebGLRenderingContext`, "true")
	e.Expect(`new OffscreenCanvas(4, 4).getContext('webgl2', 42) instanceof WebGL2RenderingContext`, "true")
	e.Expect(`(() => { try { document.createElement('canvas').getContext('webgl', {powerPreference: 'fast'}); return 'none'; } catch (err) { return err.name; } })()`, "TypeError")
	// Re-entrant options getters must not create a second context or bypass transfer/detach.
	e.Expect(`(() => {
	  var c = document.createElement('canvas');
	  var inner;
	  var outer = c.getContext('2d', { get alpha() { inner = c.getContext('webgl'); return false; } });
	  return (inner instanceof WebGLRenderingContext) + ':' + (outer === null);
	})()`, "true:true")
	e.Expect(`(() => {
	  var c = document.createElement('canvas');
	  try {
	    c.getContext('webgl', { get alpha() { c.transferControlToOffscreen(); return false; } });
	    return 'none';
	  } catch (err) {
	    return err.name;
	  }
	})()`, "InvalidStateError")
}

// TestTimerThrottleGraceRevisedOnLoadWhileHidden verifies that when a page is
// hidden while still loading (5 min grace) and finishes loading while hidden,
// intensive throttling starts 1 minute after load (capped at 5 minutes from hide).
func TestTimerThrottleGraceRevisedOnLoadWhileHidden(t *testing.T) {
	// Case 1: load finishes 10 s after hiding -> intensive at 10 s + 60 s = 70 s (well before 5 min).
	e := throttleEnv(t)
	e.Doc.ReadyState = "loading"
	e.W.SetHidden(true)
	e.Advance(10 * time.Second)
	e.W.FireLifecycle("load")
	if m := e.W.TimerThrottling(); m == "intensive" {
		t.Fatalf("intensive too early right after load: %q", m)
	}
	e.Advance(59 * time.Second)
	if m := e.W.TimerThrottling(); m == "intensive" {
		t.Fatalf("intensive too early at 59 s after load: %q", m)
	}
	e.Advance(2 * time.Second)
	if m := e.W.TimerThrottling(); m != "intensive" {
		t.Fatalf("after 61 s post-load while hidden: got %q, want intensive", m)
	}

	// Case 2: load finishes 4m30s after hiding -> intensive still capped at 5m00s from hide (not 5m30s).
	e2 := throttleEnv(t)
	e2.Doc.ReadyState = "loading"
	e2.W.SetHidden(true)
	e2.Advance(4*time.Minute + 30*time.Second)
	e2.W.FireLifecycle("load")
	e2.Advance(31 * time.Second)
	if m := e2.W.TimerThrottling(); m != "intensive" {
		t.Fatalf("at 5m01s after hide (31s after load): got %q, want intensive", m)
	}
}

// TestDialogFocusesDialogItselfWhenNoFocusableDescendant verifies HTML's dialog
// focusing steps when a focusable <dialog> has no focusable descendants or has
// the autofocus attribute itself.
func TestDialogFocusesDialogItselfWhenNoFocusableDescendant(t *testing.T) {
	e := webapitest.New(t, `<body><button id=outside>out</button><dialog id=d1 tabindex=-1><p>hello</p></dialog><dialog id=d2 tabindex=-1 autofocus><button id=inside>in</button></dialog></body>`)
	e.Run(`outside.focus(); d1.showModal();`)
	e.Expect(`document.activeElement === d1`, "true")
	e.Run(`d1.close();`)
	e.Expect(`document.activeElement === outside`, "true")

	e.Run(`d2.showModal();`)
	e.Expect(`document.activeElement === d2`, "true")
	e.Run(`d2.close();`)
	e.Expect(`document.activeElement === outside`, "true")
}
