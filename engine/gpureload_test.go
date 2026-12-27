package engine

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"browser/dom"
	"browser/platform"
	"browser/profile"
)

// shadertoyLikeHTML builds a full-canvas WebGL2 shader page with an rAF loop.
// mode:
//   - "top": canvas created in HTML, context created synchronously during load
//   - "afterload": canvas created after window load event
//   - "iframe": canvas inside a same-site iframe
func shadertoyLikeHTML(mode, iframeURL, extraBody string) string {
	const glScript = `
function startGL(canvas) {
  var gl = canvas.getContext('webgl2');
  if (!gl) { console.log('GL:none'); return; }
  var vs = gl.createShader(gl.VERTEX_SHADER);
  gl.shaderSource(vs, '#version 300 es\nvoid main(){gl_Position=vec4(0.0,0.0,0.0,1.0);}');
  gl.compileShader(vs);
  var fs = gl.createShader(gl.FRAGMENT_SHADER);
  gl.shaderSource(fs, '#version 300 es\nprecision mediump float;out vec4 o;void main(){o=vec4(1.0,0.0,0.0,1.0);}');
  gl.compileShader(fs);
  var prog = gl.createProgram();
  gl.attachShader(prog, vs);
  gl.attachShader(prog, fs);
  gl.linkProgram(prog);
  gl.useProgram(prog);
  var frames = 0;
  function tick() {
    gl.clearColor(0.2, 0.3, 0.4, 1.0);
    gl.clear(gl.COLOR_BUFFER_BIT);
    gl.drawArrays(gl.POINTS, 0, 1);
    frames++;
    if (frames === 1) console.log('GL:frame1');
    requestAnimationFrame(tick);
  }
  requestAnimationFrame(tick);
  console.log('GL:ok');
}
`
	switch mode {
	case "top":
		return `<!doctype html><style>html,body,canvas{margin:0;width:100%;height:100%;display:block}</style>` + extraBody + `<canvas id="demogl" width="64" height="64"></canvas><script>` + glScript + `startGL(document.getElementById('demogl'));</script>`
	case "afterload":
		return `<!doctype html><style>html,body,canvas{margin:0;width:100%;height:100%;display:block}</style>` + extraBody + `<script>` + glScript + `window.addEventListener('load', function(){ var c = document.createElement('canvas'); c.width = 64; c.height = 64; document.body.appendChild(c); startGL(c); });</script>`
	case "iframe":
		return `<!doctype html>` + extraBody + `<iframe id="f" src="` + iframeURL + `"></iframe>`
	default:
		panic("unknown mode " + mode)
	}
}

func waitReloadCount(t *testing.T, label string, c *atomic.Int32, want int32) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for c.Load() < want && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := c.Load(); got < want {
		t.Fatalf("%s: got %d, want >= %d", label, got, want)
	}
}

// typeIntoElement focuses element id and sends real user keystrokes.
func typeIntoElement(t *testing.T, tp *testPage, id, text string) {
	t.Helper()
	tp.do(func(d *Doc) {
		el := d.Document().GetElementByID(id)
		if el == nil {
			t.Fatalf("element %q not found", id)
		}
		d.ds.focus(el, false)
	})
	for _, r := range text {
		s := string(r)
		tp.SendInput(platform.KeyEvent{Key: s, Text: s, Down: true})
		tp.SendInput(platform.KeyEvent{Key: s, Down: false})
	}
	tp.idle()
}

// TestGPUReloadAllVariantsAndPaths verifies every GPU enabling and disabling
// path reloads a clean WebGL2 page (top-doc, post-load canvas, and same-site
// iframe) and flips the page's WebGL GPU decision accordingly.
func TestGPUReloadAllVariantsAndPaths(t *testing.T) {
	noGPUEnv(t)

	for _, variant := range []string{"top", "afterload", "iframe"} {
		t.Run(variant, func(t *testing.T) {
			var loads atomic.Int32
			var srv *httptest.Server
			srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/html")
				switch r.URL.Path {
				case "/frame":
					_, _ = w.Write([]byte(shadertoyLikeHTML("top", "", "")))
				case "/view/sfscW7":
					loads.Add(1)
					_, _ = w.Write([]byte(shadertoyLikeHTML(variant, srv.URL+"/frame", "")))
				default:
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(srv.Close)

			prof := profile.OpenInMemory()
			tp := newWebPage(t, withProfile(prof))
			tp.load(srv.URL + "/view/sfscW7")
			if !waitLog(tp, "GL:ok") {
				t.Fatalf("variant %s: WebGL2 never started, logs=%v", variant, tp.logs.get(""))
			}

			waitDecision := func(wantBit uint8) {
				t.Helper()
				tp.waitFor("decision bit", func(d *Doc) bool {
					for _, ds := range d.ds.p.allDocs() {
						if !ds.unloaded && ds.gpuDec&wantBit != 0 {
							return true
						}
					}
					return false
				})
			}
			waitDecision(gpuDecSW)

			// Path 1: per-site Allow (slow-3D hint / site-info toggle)
			before := loads.Load()
			if err := SetGPUPermission(prof.PermissionPrefs(), "127.0.0.1", profile.ToggleAllow); err != nil {
				t.Fatal(err)
			}
			waitReloadCount(t, "SetGPUPermission Allow", &loads, before+1)
			waitDecision(gpuDecGPU)

			// Path 2: per-site Block (revoke)
			before = loads.Load()
			if err := SetGPUPermission(prof.PermissionPrefs(), "127.0.0.1", profile.ToggleBlock); err != nil {
				t.Fatal(err)
			}
			waitReloadCount(t, "SetGPUPermission Block", &loads, before+1)
			waitDecision(gpuDecSW)

			// Path 3: about:settings -> 3D graphics (GPU) -> All sites (background tab)
			tp.SetVisible(false)
			sp := newTestPage(t, false, withProfile(prof))
			sp.load("about:settings")
			before = loads.Load()
			clickWhere(sp, named("input", "mode", "all"))
			if GPUModeOf(prof.Prefs()) != GPUModeAll {
				t.Fatalf("mode after click = %q, want all", GPUModeOf(prof.Prefs()))
			}
			waitReloadCount(t, "about:settings mode=all", &loads, before+1)
			waitDecision(gpuDecGPU)

			// Path 4: about:settings -> Off
			before = loads.Load()
			clickWhere(sp, named("input", "mode", "off"))
			waitReloadCount(t, "about:settings mode=off", &loads, before+1)
			waitDecision(gpuDecSW)

			// Path 5: about:settings -> Ask + per-site select Allow
			clickWhere(sp, named("input", "mode", "ask"))
			before = loads.Load()
			ipChange(sp, allOf(section("gpu"), formWith("op", "site")), "v", "allow")
			waitReloadCount(t, "about:settings site=allow", &loads, before+1)
			waitDecision(gpuDecGPU)

			// Path 6: about:settings -> per-site Reset -> back to software
			before = loads.Load()
			ipAct(sp, allOf(section("gpu"), formWith("op", "site")), nil, "do2=reset")
			waitReloadCount(t, "about:settings site=reset", &loads, before+1)
			waitDecision(gpuDecSW)
		})
	}
}

// TestGPUReloadBFCacheEvictedAndRestored verifies that enabling the GPU while
// a WebGL2 page is in the back/forward cache (e.g. same-tab navigation to
// about:settings) evicts the cached software document so Back reloads it with
// the GPU enabled; and when the policy did NOT change, Back restores the page
// with UsesWebGL() intact and future policy changes still reload it.
func TestGPUReloadBFCacheEvictedAndRestored(t *testing.T) {
	noGPUEnv(t)

	var loads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/view/sfscW7":
			loads.Add(1)
			_, _ = w.Write([]byte(shadertoyLikeHTML("top", "", "")))
		case "/other":
			_, _ = w.Write([]byte(`<!doctype html><title>other</title><p>plain</p>`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	prof := profile.OpenInMemory()
	tp := newWebPage(t, withProfile(prof))
	tp.load(srv.URL + "/view/sfscW7")
	if !waitLog(tp, "GL:ok") {
		t.Fatalf("WebGL2 did not start")
	}

	// Sub-case A: navigate away (BFCache), do NOT change policy, go Back -> restores from BFCache,
	// keeps UsesWebGL() true, and a subsequent GPU enable still reloads it.
	tp.load(srv.URL + "/other")
	before := loads.Load()
	tp.Back()
	tp.waitFor("back to shader (cached)", func(d *Doc) bool { return d.ds.url.Path == "/view/sfscW7" })
	if loads.Load() != before {
		t.Fatalf("expected BFCache restore when policy unchanged, got reload (%d -> %d)", before, loads.Load())
	}
	if !tp.UsesWebGL() {
		t.Fatal("UsesWebGL() became false after BFCache restore")
	}
	// Verify a subsequent GPU enable still reloads the BFCache-restored page.
	before = loads.Load()
	if err := SetGPUPermission(prof.PermissionPrefs(), "127.0.0.1", profile.ToggleAllow); err != nil {
		t.Fatal(err)
	}
	waitReloadCount(t, "enable GPU after BFCache restore", &loads, before+1)
	tp.waitFor("gpuDecGPU after restore reload", func(d *Doc) bool { return d.ds.gpuDec&gpuDecGPU != 0 })
	before = loads.Load()
	if err := SetGPUPermission(prof.PermissionPrefs(), "127.0.0.1", profile.ToggleBlock); err != nil {
		t.Fatal(err)
	}
	waitReloadCount(t, "disable GPU before settings nav", &loads, before+1)
	tp.waitFor("gpuDecSW before settings nav", func(d *Doc) bool { return d.ds.gpuDec&gpuDecSW != 0 })

	// Sub-case B: navigate in the same tab to about:settings (WebGL page enters BFCache),
	// enable GPU there, and go Back -> MUST reload fresh with GPU enabled.
	tp.load("about:settings")
	clickWhere(tp, named("input", "mode", "all"))
	if GPUModeOf(prof.Prefs()) != GPUModeAll {
		t.Fatalf("settings mode = %q, want all", GPUModeOf(prof.Prefs()))
	}
	before = loads.Load()
	tp.Back()
	tp.waitFor("back to shader (reloaded)", func(d *Doc) bool {
		if d.ds.url.Path != "/view/sfscW7" {
			return false
		}
		for _, ds := range d.ds.p.allDocs() {
			if !ds.unloaded && ds.gpuDec&gpuDecGPU != 0 {
				return true
			}
		}
		return false
	})
	if loads.Load() <= before {
		t.Fatalf("BFCache restored stale software WebGL instead of reloading (loads=%d)", loads.Load())
	}
}

// TestGPUReloadUnsavedStatePolicy verifies Requirement 3 at the engine level:
// auto-reload ONLY when no text was typed into a form field or contenteditable
// and no beforeunload handler is registered; otherwise keep the page intact and
// emit Config.OnReloadNotice.
func TestGPUReloadUnsavedStatePolicy(t *testing.T) {
	noGPUEnv(t)

	cases := []struct {
		name       string
		html       string
		setup      func(t *testing.T, tp *testPage)
		clearState func(t *testing.T, tp *testPage) // optional: removing beforeunload allows auto-reload
		wantAuto   bool
	}{
		{
			name:     "typed_input",
			html:     shadertoyLikeHTML("top", "", `<input id="in" type="text">`),
			setup:    func(t *testing.T, tp *testPage) { typeIntoElement(t, tp, "in", "draft") },
			wantAuto: false,
		},
		{
			name:     "typed_textarea",
			html:     shadertoyLikeHTML("top", "", `<textarea id="ta"></textarea>`),
			setup:    func(t *testing.T, tp *testPage) { typeIntoElement(t, tp, "ta", "shader code") },
			wantAuto: false,
		},
		{
			name:     "typed_contenteditable",
			html:     shadertoyLikeHTML("top", "", `<div id="ce" contenteditable style="width:200px;height:40px"></div>`),
			setup:    func(t *testing.T, tp *testPage) { typeIntoElement(t, tp, "ce", "notes") },
			wantAuto: false,
		},
		{
			name: "script_value_is_not_user_typed",
			html: shadertoyLikeHTML("top", "", `<input id="in" type="text"><script>document.getElementById('in').value = 'prefilled';</script>`),
			setup: func(t *testing.T, tp *testPage) {
				tp.waitFor("script value", func(d *Doc) bool { return d.Document().GetElementByID("in").Value() == "prefilled" })
			},
			wantAuto: true,
		},
		{
			name: "beforeunload_addEventListener",
			html: shadertoyLikeHTML("top", "", `<button id="b" style="width:80px;height:30px">b</button><script>window._bu = function(e){ e.preventDefault() }; addEventListener('beforeunload', window._bu);</script>`),
			setup: func(t *testing.T, tp *testPage) {
				tp.click("b")
				tp.waitFor("stickyActivation", func(d *Doc) bool { return d.ds.stickyActivation })
			},
			clearState: func(t *testing.T, tp *testPage) {
				tp.Eval(`removeEventListener('beforeunload', window._bu);`)
			},
			wantAuto: false,
		},
		{
			name: "beforeunload_onbeforeunload",
			html: shadertoyLikeHTML("top", "", `<button id="b" style="width:80px;height:30px">b</button><script>window.onbeforeunload = function(){ return 'stay'; };</script>`),
			setup: func(t *testing.T, tp *testPage) {
				tp.click("b")
				tp.waitFor("stickyActivation", func(d *Doc) bool { return d.ds.stickyActivation })
			},
			wantAuto: false,
		},
		{
			name: "beforeunload_body_attr",
			html: `<!doctype html><body onbeforeunload="return 'stay'"><button id="b" style="width:80px;height:30px">b</button><canvas id="demogl" width="64" height="64"></canvas><script>document.getElementById('demogl').getContext('webgl2'); console.log('GL:ok');</script></body>`,
			setup: func(t *testing.T, tp *testPage) {
				tp.click("b")
				tp.waitFor("stickyActivation", func(d *Doc) bool { return d.ds.stickyActivation })
			},
			wantAuto: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var reloads atomic.Int32
			oldReload := gpuReload
			gpuReload = func(p *Page) { reloads.Add(1) }
			t.Cleanup(func() { gpuReload = oldReload })

			var mu sync.Mutex
			var notices []ReloadNotice
			lastNotice := func() (ReloadNotice, bool) {
				mu.Lock()
				defer mu.Unlock()
				if len(notices) == 0 {
					return ReloadNotice{}, false
				}
				return notices[len(notices)-1], true
			}

			srv := newServer(t, map[string]string{"/p": tc.html})
			prof := profile.OpenInMemory()
			tp := newWebPage(t, withProfile(prof), func(c *Config) {
				c.OnReloadNotice = func(n ReloadNotice) {
					mu.Lock()
					notices = append(notices, n)
					mu.Unlock()
				}
			})
			tp.load(srv.URL + "/p")
			if !waitLog(tp, "GL:ok") {
				t.Fatalf("WebGL2 did not start")
			}
			if tc.setup != nil {
				tc.setup(t, tp)
			}

			if err := SetGPUPermission(prof.PermissionPrefs(), "127.0.0.1", profile.ToggleAllow); err != nil {
				t.Fatal(err)
			}
			tp.idle()

			if tc.wantAuto {
				waitReloadCount(t, "auto reload", &reloads, 1)
				if n, ok := lastNotice(); ok && n.Needed {
					t.Fatalf("unexpected reload notice on clean page: %+v", n)
				}
				return
			}

			// Must NOT reload silently; must notify UI.
			time.Sleep(100 * time.Millisecond)
			if reloads.Load() != 0 {
				t.Fatalf("reloaded silently despite unsaved state (%s)", tc.name)
			}
			tp.waitFor("reload notice needed", func(*Doc) bool {
				n, ok := lastNotice()
				return ok && n.Needed && n.Reason == ReloadReasonGPU
			})

			// Reverting GPU before reload dismisses the notice (proving ds.gpuDec was NOT wiped).
			if err := SetGPUPermission(prof.PermissionPrefs(), "127.0.0.1", profile.ToggleBlock); err != nil {
				t.Fatal(err)
			}
			tp.waitFor("reload notice cleared on revert", func(*Doc) bool {
				n, ok := lastNotice()
				return ok && !n.Needed && n.Reason == ReloadReasonGPU
			})

			// Re-enabling shows the notice again (or auto-reloads if state was cleared).
			if tc.clearState != nil {
				tc.clearState(t, tp)
				if err := SetGPUPermission(prof.PermissionPrefs(), "127.0.0.1", profile.ToggleAllow); err != nil {
					t.Fatal(err)
				}
				waitReloadCount(t, "auto reload after clearing beforeunload", &reloads, 1)
			} else {
				if err := SetGPUPermission(prof.PermissionPrefs(), "127.0.0.1", profile.ToggleAllow); err != nil {
					t.Fatal(err)
				}
				tp.waitFor("reload notice re-shown", func(*Doc) bool {
					n, ok := lastNotice()
					return ok && n.Needed && n.Reason == ReloadReasonGPU
				})
			}
		})
	}
}

// TestGPUReloadUnsavedStateInChildFrame checks that user-typed text or a
// beforeunload handler inside a child iframe also suppresses automatic reload.
func TestGPUReloadUnsavedStateInChildFrame(t *testing.T) {
	noGPUEnv(t)

	var reloads atomic.Int32
	oldReload := gpuReload
	gpuReload = func(p *Page) { reloads.Add(1) }
	t.Cleanup(func() { gpuReload = oldReload })

	var mu sync.Mutex
	var last ReloadNotice
	var gotNotice atomic.Bool

	pages := map[string]string{
		"/child": `<!doctype html><input id="cin" type="text">`,
	}
	s := newServer(t, pages)
	pages["/top"] = shadertoyLikeHTML("top", "", `<iframe id="cf" src="`+s.URL+`/child"></iframe>`)

	prof := profile.OpenInMemory()
	tp := newWebPage(t, withProfile(prof), func(c *Config) {
		c.OnReloadNotice = func(n ReloadNotice) {
			mu.Lock()
			last = n
			mu.Unlock()
			gotNotice.Store(true)
		}
	})
	tp.load(s.URL + "/top")
	if !waitLog(tp, "GL:ok") {
		t.Fatal("WebGL2 did not start")
	}
	tp.waitFor("child frame", func(d *Doc) bool {
		fs := d.ds.childFrames()
		return len(fs) == 1 && fs[0].doc.GetElementByID("cin") != nil
	})
	tp.do(func(d *Doc) {
		ch := d.ds.childFrames()[0]
		el := ch.doc.GetElementByID("cin")
		ch.focus(el, false)
		ch.edit(el, nil, "hello", "insertText", 0, 0)
	})
	_ = SetGPUPermission(prof.PermissionPrefs(), "127.0.0.1", profile.ToggleAllow)
	tp.waitFor("child frame notice", func(*Doc) bool { return gotNotice.Load() })
	if reloads.Load() != 0 {
		t.Fatal("reloaded silently despite user text typed in child iframe")
	}
	mu.Lock()
	n := last
	mu.Unlock()
	if !n.Needed || n.Reason != ReloadReasonGPU {
		t.Fatalf("notice %+v", n)
	}
}

// TestJSReloadForSettingPolicy verifies ReloadForSetting(ReloadReasonJS):
// reloads automatically when clean, shows notice when user typed text or
// registered beforeunload, and hides notice when reverted to the running tier.
func TestJSReloadForSettingPolicy(t *testing.T) {
	t.Parallel()
	var loads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/p" {
			http.NotFound(w, r)
			return
		}
		loads.Add(1)
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><input id="in" type="text"><script>window.ran = true;</script>`))
	}))
	t.Cleanup(srv.Close)

	prof := profile.OpenInMemory()
	var mu sync.Mutex
	var notices []ReloadNotice
	lastNotice := func() (ReloadNotice, bool) {
		mu.Lock()
		defer mu.Unlock()
		if len(notices) == 0 {
			return ReloadNotice{}, false
		}
		return notices[len(notices)-1], true
	}

	tp := newWebPage(t, withProfile(prof), func(c *Config) {
		c.OnReloadNotice = func(n ReloadNotice) {
			mu.Lock()
			notices = append(notices, n)
			mu.Unlock()
		}
	})
	tp.load(srv.URL + "/p")

	// Clean page: blocking JS and calling ReloadForSetting reloads automatically.
	_ = prof.Prefs().SetSiteJSTier("127.0.0.1", profile.JSBlocked)
	before := loads.Load()
	tp.ReloadForSetting(ReloadReasonJS)
	waitReloadCount(t, "clean JS reload", &loads, before+1)

	// Now user types into the input on the JS-blocked page, then re-enables JS:
	// must NOT reload silently, must emit ReloadNotice(JS, true).
	typeIntoElement(t, tp, "in", "my form text")
	_ = prof.Prefs().SetSiteJSTier("127.0.0.1", profile.JSAllowed)
	before = loads.Load()
	tp.ReloadForSetting(ReloadReasonJS)
	tp.waitFor("JS reload notice", func(*Doc) bool {
		n, ok := lastNotice()
		return ok && n.Needed && n.Reason == ReloadReasonJS
	})
	if loads.Load() != before {
		t.Fatal("ReloadForSetting reloaded silently despite typed text")
	}
	// Verify typed text survived untouched.
	var gotVal string
	tp.do(func(d *Doc) {
		if el := d.Document().GetElementByID("in"); el != nil {
			gotVal = el.Value()
		}
	})
	if gotVal != "my form text" {
		t.Fatalf("typed value = %q, want %q", gotVal, "my form text")
	}

	// Reverting JS back to Blocked (matching the running document) clears the notice.
	_ = prof.Prefs().SetSiteJSTier("127.0.0.1", profile.JSBlocked)
	tp.ReloadForSetting(ReloadReasonJS)
	tp.waitFor("JS notice cleared on revert", func(*Doc) bool {
		n, ok := lastNotice()
		return ok && !n.Needed && n.Reason == ReloadReasonJS
	})
	if loads.Load() != before {
		t.Fatal("reverting JS tier caused unexpected reload")
	}

	// Explicit Reload() after allowing clears notices when the new document installs.
	_ = prof.Prefs().SetSiteJSTier("127.0.0.1", profile.JSAllowed)
	tp.ReloadForSetting(ReloadReasonJS)
	tp.waitFor("JS notice shown again", func(*Doc) bool {
		n, ok := lastNotice()
		return ok && n.Needed && n.Reason == ReloadReasonJS
	})
	tp.Reload()
	waitReloadCount(t, "explicit reload", &loads, before+1)
	tp.waitFor("notice cleared after reload", func(*Doc) bool {
		n, ok := lastNotice()
		return ok && !n.Needed
	})
	_ = dom.ElementNode
}

// TestGPUReloadCapRevocationBypass verifies that filling 64 child frames or
// BFCache entries with WebGL decisions cannot prevent GPU revocation or
// enabling on the active page (no 64-entry decision-map cap).
func TestGPUReloadCapRevocationBypass(t *testing.T) {
	noGPUEnv(t)

	t.Run("64_cross_site_iframes", func(t *testing.T) {
		var reloads atomic.Int32
		oldReload := gpuReload
		gpuReload = func(p *Page) { reloads.Add(1) }
		t.Cleanup(func() { gpuReload = oldReload })

		pages := map[string]string{"/f": `<!doctype html><p>frame</p>`}
		s := newServer(t, pages)
		cross := strings.Replace(s.URL, "127.0.0.1", "localhost", 1)
		var b strings.Builder
		b.WriteString(`<!doctype html>`)
		for i := 0; i < maxFramesPerPage; i++ {
			fmt.Fprintf(&b, `<iframe src="%s/f"></iframe>`, cross)
		}
		pages["/top"] = b.String()

		prof := profile.OpenInMemory()
		if err := SetGPUPermission(prof.PermissionPrefs(), "127.0.0.1", profile.ToggleAllow); err != nil {
			t.Fatal(err)
		}
		tp := newWebPage(t, withProfile(prof))
		tp.load(s.URL + "/top")
		tp.waitFor("64 child frames", func(d *Doc) bool { return len(d.ds.childFrames()) == maxFramesPerPage })

		// All 64 cross-site frames decide first (software), then top decides (GPU).
		var topAllowed bool
		tp.do(func(d *Doc) {
			for _, f := range d.ds.childFrames() {
				if (webHost{&host{f}}).WebGLUseGPU() {
					t.Errorf("cross-site frame unexpectedly allowed GPU")
				}
			}
			topAllowed = (webHost{&host{d.ds}}).WebGLUseGPU()
		})
		if !topAllowed {
			t.Fatal("top-level document on allowed site did not get GPU")
		}

		// Revoking GPU for 127.0.0.1 MUST reload the page.
		if err := SetGPUPermission(prof.PermissionPrefs(), "127.0.0.1", profile.ToggleBlock); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(2 * time.Second)
		for reloads.Load() < 1 && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if reloads.Load() < 1 {
			t.Fatal("GPU revocation bypassed when 64 cross-site iframes decided WebGL first")
		}
	})

	t.Run("bfcache_starvation", func(t *testing.T) {
		var reloads atomic.Int32
		oldReload := gpuReload
		gpuReload = func(p *Page) { reloads.Add(1) }
		t.Cleanup(func() { gpuReload = oldReload })

		pages := map[string]string{"/f": `<!doctype html><p>frame</p>`}
		s := newServer(t, pages)
		for idx := 0; idx < 5; idx++ {
			var b strings.Builder
			b.WriteString(`<!doctype html>`)
			for i := 0; i < 16; i++ {
				fmt.Fprintf(&b, `<iframe src="%s/f"></iframe>`, s.URL)
			}
			pages[fmt.Sprintf("/p%d", idx)] = b.String()
		}

		prof := profile.OpenInMemory()
		tp := newWebPage(t, withProfile(prof))
		for idx := 0; idx < 5; idx++ {
			tp.load(fmt.Sprintf("%s/p%d", s.URL, idx))
			tp.waitFor("16 frames", func(d *Doc) bool { return len(d.ds.childFrames()) == 16 })
			tp.do(func(d *Doc) {
				for _, f := range d.ds.childFrames() {
					_ = (webHost{&host{f}}).WebGLUseGPU()
				}
				_ = (webHost{&host{d.ds}}).WebGLUseGPU()
			})
		}

		if err := SetGPUPermission(prof.PermissionPrefs(), "127.0.0.1", profile.ToggleAllow); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(2 * time.Second)
		for reloads.Load() < 1 && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if reloads.Load() < 1 {
			t.Fatal("BFCache WebGL docs starved GPU reload on active page")
		}
	})
}

// TestGPUReloadDownloadKeepsTracking verifies that when a GPU-triggered reload
// does not replace the document (e.g. server replies Content-Disposition:
// attachment), the active document's GPU decision remains tracked for
// subsequent policy changes and BFCache eviction.
func TestGPUReloadDownloadKeepsTracking(t *testing.T) {
	noGPUEnv(t)

	var nextAttachment atomic.Bool
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/gl":
			hits.Add(1)
			if nextAttachment.Swap(false) {
				w.Header().Set("Content-Type", "application/octet-stream")
				w.Header().Set("Content-Disposition", `attachment; filename="stay.bin"`)
				_, _ = w.Write([]byte("binary"))
				return
			}
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(shadertoyLikeHTML("top", "", "")))
		case "/other":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<!doctype html><title>other</title><p>plain</p>`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	prof := profile.OpenInMemory()
	if err := SetGPUPermission(prof.PermissionPrefs(), "127.0.0.1", profile.ToggleAllow); err != nil {
		t.Fatal(err)
	}
	tp := newWebPage(t, withProfile(prof))
	tp.load(srv.URL + "/gl")
	if !waitLog(tp, "GL:ok") {
		t.Fatal("WebGL2 did not start")
	}
	var origGen uint64
	tp.do(func(d *Doc) { origGen = d.ds.gen })

	// Revoke GPU while the server answers the reload with a download attachment,
	// leaving the original GPU document running in place.
	before := hits.Load()
	nextAttachment.Store(true)
	if err := SetGPUPermission(prof.PermissionPrefs(), "127.0.0.1", profile.ToggleBlock); err != nil {
		t.Fatal(err)
	}
	waitReloadCount(t, "download reload request", &hits, before+1)
	tp.waitFor("not loading after download", func(d *Doc) bool { return !d.ds.p.loading })
	tp.do(func(d *Doc) {
		if d.ds.gen != origGen {
			t.Fatalf("document replaced unexpectedly (%d -> %d)", origGen, d.ds.gen)
		}
	})

	// 1. Navigating away (putting the stale GPU doc in BFCache) and pressing Back
	// MUST evict it and reload fresh under the revoked policy.
	tp.load(srv.URL + "/other")
	before = hits.Load()
	tp.Back()
	tp.waitFor("back to /gl", func(d *Doc) bool { return d.ds.url.Path == "/gl" && d.ds.gpuDec&gpuDecSW != 0 })
	if hits.Load() <= before {
		t.Fatal("stale GPU document restored from BFCache after download-aborted reload")
	}

	// 2. Also verify a subsequent policy change (Ask -> Off) still triggers reload
	// after a download-aborted reload.
	before = hits.Load()
	if err := SetGPUPermission(prof.PermissionPrefs(), "127.0.0.1", profile.ToggleAllow); err != nil {
		t.Fatal(err)
	}
	waitReloadCount(t, "re-allowed reload", &hits, before+1)
	tp.waitFor("gpuDecGPU set", func(d *Doc) bool { return d.ds.gpuDec&gpuDecGPU != 0 })

	before = hits.Load()
	nextAttachment.Store(true)
	if err := SetGPUPermission(prof.PermissionPrefs(), "127.0.0.1", profile.ToggleBlock); err != nil {
		t.Fatal(err)
	}
	waitReloadCount(t, "second download reload request", &hits, before+1)
	tp.waitFor("idle after second download", func(d *Doc) bool { return !d.ds.p.loading })

	before = hits.Load()
	if err := SetGPUMode(prof.Prefs(), GPUModeOff); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for hits.Load() < before+1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if hits.Load() < before+1 {
		t.Fatal("subsequent policy change failed to reload document kept alive by download response")
	}
}

// TestGPUReloadBeforeUnloadGating verifies that beforeunload only suppresses
// automatic reload when the frame has sticky user activation and is not
// sandboxed without allow-modals (matching engine/beforeunload.go).
func TestGPUReloadBeforeUnloadGating(t *testing.T) {
	noGPUEnv(t)

	cases := []struct {
		name     string
		topHTML  func(base string) string
		child    string
		setup    func(t *testing.T, tp *testPage)
		wantAuto bool
	}{
		{
			name: "unactivated_beforeunload_auto_reloads",
			topHTML: func(string) string {
				return shadertoyLikeHTML("top", "", `<script>addEventListener('beforeunload', function(e){ e.preventDefault(); });</script>`)
			},
			wantAuto: true,
		},
		{
			name:  "sandboxed_iframe_no_modals_auto_reloads",
			child: `<!doctype html><button id="cb" style="width:100px;height:40px">c</button><script>addEventListener('beforeunload', function(e){ e.preventDefault(); });</script>`,
			topHTML: func(base string) string {
				return shadertoyLikeHTML("top", "", `<iframe id="sf" sandbox="allow-scripts" src="`+base+`/child" style="width:140px;height:60px"></iframe>`)
			},
			setup: func(t *testing.T, tp *testPage) {
				tp.waitFor("sandbox child", func(d *Doc) bool {
					return len(d.ds.childFrames()) == 1 && d.ds.childFrames()[0].doc.GetElementByID("cb") != nil
				})
				tp.do(func(d *Doc) { d.ds.childFrames()[0].stickyActivation = true })
			},
			wantAuto: true,
		},
		{
			name:  "sandboxed_iframe_allow_modals_suppresses",
			child: `<!doctype html><button id="cb" style="width:100px;height:40px">c</button><script>addEventListener('beforeunload', function(e){ e.preventDefault(); });</script>`,
			topHTML: func(base string) string {
				return shadertoyLikeHTML("top", "", `<iframe id="sf" sandbox="allow-scripts allow-modals" src="`+base+`/child" style="width:140px;height:60px"></iframe>`)
			},
			setup: func(t *testing.T, tp *testPage) {
				tp.waitFor("sandbox child", func(d *Doc) bool {
					return len(d.ds.childFrames()) == 1 && d.ds.childFrames()[0].doc.GetElementByID("cb") != nil
				})
				tp.do(func(d *Doc) { d.ds.childFrames()[0].stickyActivation = true })
			},
			wantAuto: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var reloads atomic.Int32
			oldReload := gpuReload
			gpuReload = func(p *Page) { reloads.Add(1) }
			t.Cleanup(func() { gpuReload = oldReload })

			var gotNotice atomic.Bool
			pages := map[string]string{}
			if tc.child != "" {
				pages["/child"] = tc.child
			}
			s := newServer(t, pages)
			pages["/p"] = tc.topHTML(s.URL)

			prof := profile.OpenInMemory()
			tp := newWebPage(t, withProfile(prof), func(c *Config) {
				c.OnReloadNotice = func(n ReloadNotice) {
					if n.Needed && n.Reason == ReloadReasonGPU {
						gotNotice.Store(true)
					}
				}
			})
			tp.load(s.URL + "/p")
			if !waitLog(tp, "GL:ok") {
				t.Fatal("WebGL2 did not start")
			}
			if tc.setup != nil {
				tc.setup(t, tp)
			}

			if err := SetGPUPermission(prof.PermissionPrefs(), "127.0.0.1", profile.ToggleAllow); err != nil {
				t.Fatal(err)
			}
			tp.idle()

			if tc.wantAuto {
				deadline := time.Now().Add(2 * time.Second)
				for reloads.Load() < 1 && time.Now().Before(deadline) {
					time.Sleep(10 * time.Millisecond)
				}
				if reloads.Load() < 1 {
					t.Fatalf("%s: expected automatic reload, got reloads=%d notice=%v", tc.name, reloads.Load(), gotNotice.Load())
				}
			} else {
				time.Sleep(100 * time.Millisecond)
				if reloads.Load() != 0 {
					t.Fatalf("%s: reloaded silently", tc.name)
				}
				tp.waitFor("notice", func(*Doc) bool { return gotNotice.Load() })
			}
		})
	}
}

// TestGPUReloadPOSTExecCommandAndIME covers POST resubmission suppression,
// document.execCommand not marking userEdited, and IME composition marking
// userEdited.
func TestGPUReloadPOSTExecCommandAndIME(t *testing.T) {
	noGPUEnv(t)

	t.Run("post_suppresses_auto_reload", func(t *testing.T) {
		var reloads atomic.Int32
		oldReload := gpuReload
		gpuReload = func(p *Page) { reloads.Add(1) }
		t.Cleanup(func() { gpuReload = oldReload })

		var gotNotice atomic.Bool
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			switch r.URL.Path {
			case "/form":
				_, _ = w.Write([]byte(`<!doctype html><form id="f" method="POST" action="/result"><input name="x" value="1"></form><script>document.getElementById('f').submit();</script>`))
			case "/result":
				_, _ = w.Write([]byte(shadertoyLikeHTML("top", "", "")))
			default:
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(srv.Close)

		prof := profile.OpenInMemory()
		tp := newWebPage(t, withProfile(prof), func(c *Config) {
			c.OnReloadNotice = func(n ReloadNotice) {
				if n.Needed && n.Reason == ReloadReasonGPU {
					gotNotice.Store(true)
				}
			}
		})
		tp.load(srv.URL + "/form")
		tp.waitFor("post result", func(d *Doc) bool { return d.ds.url.Path == "/result" })
		if !waitLog(tp, "GL:ok") {
			t.Fatal("WebGL2 did not start")
		}
		if err := SetGPUPermission(prof.PermissionPrefs(), "127.0.0.1", profile.ToggleAllow); err != nil {
			t.Fatal(err)
		}
		tp.waitFor("POST notice", func(*Doc) bool { return gotNotice.Load() })
		if reloads.Load() != 0 {
			t.Fatal("reloaded POST result silently")
		}
	})

	t.Run("execCommand_is_not_user_edited", func(t *testing.T) {
		var reloads atomic.Int32
		oldReload := gpuReload
		gpuReload = func(p *Page) { reloads.Add(1) }
		t.Cleanup(func() { gpuReload = oldReload })

		srv := newServer(t, map[string]string{
			"/p": shadertoyLikeHTML("top", "", `<input id="in" type="text" value="a"><script>var el=document.getElementById('in'); el.focus(); el.setSelectionRange(1,1); document.execCommand('insertText', false, 'b');</script>`),
		})
		prof := profile.OpenInMemory()
		tp := newWebPage(t, withProfile(prof))
		tp.load(srv.URL + "/p")
		if !waitLog(tp, "GL:ok") {
			t.Fatal("WebGL2 did not start")
		}
		tp.waitFor("execCommand value", func(d *Doc) bool { return d.Document().GetElementByID("in").Value() == "ab" })
		if err := SetGPUPermission(prof.PermissionPrefs(), "127.0.0.1", profile.ToggleAllow); err != nil {
			t.Fatal(err)
		}
		waitReloadCount(t, "execCommand auto reload", &reloads, 1)
	})

	t.Run("ime_composition_marks_user_edited", func(t *testing.T) {
		var reloads atomic.Int32
		oldReload := gpuReload
		gpuReload = func(p *Page) { reloads.Add(1) }
		t.Cleanup(func() { gpuReload = oldReload })

		var gotNotice atomic.Bool
		srv := newServer(t, map[string]string{
			"/p": shadertoyLikeHTML("top", "", `<input id="in" type="text">`),
		})
		prof := profile.OpenInMemory()
		tp := newWebPage(t, withProfile(prof), func(c *Config) {
			c.OnReloadNotice = func(n ReloadNotice) {
				if n.Needed && n.Reason == ReloadReasonGPU {
					gotNotice.Store(true)
				}
			}
		})
		tp.load(srv.URL + "/p")
		if !waitLog(tp, "GL:ok") {
			t.Fatal("WebGL2 did not start")
		}
		tp.do(func(d *Doc) {
			el := d.Document().GetElementByID("in")
			d.ds.focus(el, false)
		})
		tp.SendInput(platform.CompositionEvent{Kind: platform.CompositionStart})
		tp.SendInput(platform.CompositionEvent{Kind: platform.CompositionUpdate, Text: "漢", Cursor: len("漢")})
		tp.waitFor("IME value", func(d *Doc) bool { return d.Document().GetElementByID("in").Value() == "漢" })
		if err := SetGPUPermission(prof.PermissionPrefs(), "127.0.0.1", profile.ToggleAllow); err != nil {
			t.Fatal(err)
		}
		tp.waitFor("IME notice", func(*Doc) bool { return gotNotice.Load() })
		if reloads.Load() != 0 {
			t.Fatal("reloaded silently despite IME composition")
		}
	})
}
