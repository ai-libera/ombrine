package ui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"browser/engine"
	"browser/platform"
	"browser/profile"
)

const shadertoyTestPage = `<!doctype html><title>shader</title>
<canvas id="demogl" width="64" height="64"></canvas>
<script>
var gl = document.getElementById('demogl').getContext('webgl2');
if (gl) {
  function tick(){ gl.clearColor(0.2, 0.3, 0.4, 1); gl.clear(gl.COLOR_BUFFER_BIT); requestAnimationFrame(tick); }
  requestAnimationFrame(tick);
  document.title = 'shader-ready';
}
</script>`

const shadertoyWithInputPage = `<!doctype html><title>shader-form</title>
<input id="in" type="text" style="width:200px;height:30px">
<canvas id="demogl" width="64" height="64"></canvas>
<script>
var gl = document.getElementById('demogl').getContext('webgl2');
if (gl) {
  function tick(){ gl.clearColor(0.2, 0.3, 0.4, 1); gl.clear(gl.COLOR_BUFFER_BIT); requestAnimationFrame(tick); }
  requestAnimationFrame(tick);
  document.title = 'shader-form-ready';
}
</script>`

const jsWithInputPage = `<!doctype html><title>js-on</title>
<input id="in" type="text" style="width:200px;height:30px">
<script>document.title = 'js-ran';</script>`

func waitReloadBar(t *testing.T, b *Browser, wantReason engine.ReloadNoticeReason) {
	t.Helper()
	waitUntil(t, "reload bar "+string(wantReason), func() (ok bool) {
		onUI(t, b, func() {
			r, shown := b.gpuBarCur()
			ok = shown && r.kind == barReload && r.reason == wantReason
		})
		return
	})
}

func reloadBarClick(t *testing.T, b *Browser, win *fancyWindow, which string) {
	t.Helper()
	if which != "close" {
		waitUntil(t, "reload bar input delay", func() (ok bool) { onUI(t, b, func() { ok = !b.gpuBarEarly() }); return })
	}
	var x, y int
	onUI(t, b, func() {
		r, ok := b.gpuBarRect()
		if !ok {
			t.Fatal("reload bar not shown")
		}
		_, allow, _, closeR := b.gpuBarParts(b.painter(nil), r)
		if which == "reload" {
			x, y = centerOf(allow, b.scale)
		} else {
			x, y = centerOf(closeR, b.scale)
		}
	})
	click(win, x, y)
}

func typeInCurrentPageInput(t *testing.T, b *Browser, id, text string) {
	t.Helper()
	var p *engine.Page
	onUI(t, b, func() { p = b.cur().page })
	// Wait until the input has a layout box, then click it (without pre-focusing
	// via SetFocus, so engine's ds.focus wires editNode) and send real keystrokes.
	var x, y int
	waitUntil(t, "input layout box", func() (ok bool) {
		p.Do(context.Background(), func(d *engine.Doc) {
			el := d.Document().GetElementByID(id)
			if el == nil {
				return
			}
			bb, got := d.Layout().BorderBox(el)
			if got {
				x, y = int((bb.Min.X+bb.Max.X)/2), int((bb.Min.Y+bb.Max.Y)/2)
				ok = true
			}
		})
		return
	})
	p.SendInput(platform.MouseEvent{X: x, Y: y, Kind: platform.MouseMove})
	p.SendInput(platform.MouseEvent{X: x, Y: y, Kind: platform.MouseDown, Button: platform.ButtonLeft, Buttons: 1})
	p.SendInput(platform.MouseEvent{X: x, Y: y, Kind: platform.MouseUp, Button: platform.ButtonLeft})
	for _, r := range text {
		s := string(r)
		p.SendInput(platform.KeyEvent{Key: s, Text: s, Down: true})
		p.SendInput(platform.KeyEvent{Key: s, Down: false})
	}
	waitUntil(t, "typed text in input", func() (ok bool) {
		p.Do(context.Background(), func(d *engine.Doc) {
			if el := d.Document().GetElementByID(id); el != nil {
				ok = el.Value() == text
			}
		})
		return
	})
}

func waitCountUI(t *testing.T, label string, c *atomic.Int32, want int32) {
	t.Helper()
	waitUntil(t, label, func() bool { return c.Load() >= want })
}

func TestGPUReloadUIPaths(t *testing.T) {
	if _, forced := engine.GPUEnvOverride(); forced {
		t.Skip("BROWSER_GPU is set")
	}
	var loads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/view/sfscW7" {
			http.NotFound(w, r)
			return
		}
		loads.Add(1)
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(shadertoyTestPage))
	}))
	t.Cleanup(srv.Close)

	prof := guiProfile()
	_ = prof.Prefs().Update(func(p *profile.Prefs) { p.JavaScript = true; p.JavaScriptSet = true })
	win := newFancy(900, 600, 1)
	b, done := startMenuUI(t, Config{Window: win, Home: srv.URL + "/view/sfscW7", Profile: prof, Scripting: true, Quiet: true})
	defer quitUI(t, win, done)

	waitUntil(t, "webgl ready", func() bool { return strings.HasPrefix(win.Title(), "shader-ready") })
	onUI(t, b, func() { b.jsHintDone() })

	// 1. Slow-3D hint bar -> Allow -> auto-reloads clean page
	onUI(t, b, func() { b.gpuGotHint(b.cur(), engine.GPUHint{Site: "127.0.0.1"}) })
	waitUntil(t, "gpu bar", func() bool { return gpuBarShownNow(t, b) == "127.0.0.1" })
	before := loads.Load()
	gpuBarClick(t, b, win, "allow")
	waitUntil(t, "permission allow", func() bool { return engine.GPUPermission(prof.PermissionPrefs(), "127.0.0.1") == profile.ToggleAllow })
	waitCountUI(t, "slow-3D Allow reload", &loads, before+1)
	waitUntil(t, "uses webgl after reload 1", func() (ok bool) {
		onUI(t, b, func() { ok = b.cur().page.UsesWebGL() })
		return
	})

	// 2. Site-info popup -> toggle off (Block) -> auto-reloads
	click(win, int(addrX+16), int(tabH+toolH/2))
	var gpuRow [2]int
	waitUntil(t, "siteinfo perm-gpu", func() bool {
		var ok bool
		onUI(t, b, func() {
			if b.pop.kind != popupSiteInfo {
				return
			}
			items := b.popupItems()
			_, rows := b.popupRect(items)
			for i, it := range items {
				if it.id == "perm-gpu" {
					gpuRow = [2]int{int(rows[i].Min.X + 60), int(rows[i].Min.Y + rows[i].H()/2)}
					ok = true
				}
			}
		})
		return ok
	})
	before = loads.Load()
	click(win, gpuRow[0], gpuRow[1])
	waitUntil(t, "permission block", func() bool { return engine.GPUPermission(prof.PermissionPrefs(), "127.0.0.1") == profile.ToggleBlock })
	waitCountUI(t, "site-info Block reload", &loads, before+1)
	onUI(t, b, func() { b.closePopup() })
	waitUntil(t, "uses webgl before settings nav", func() (ok bool) {
		onUI(t, b, func() { ok = b.cur().page.UsesWebGL() })
		return
	})

	// 3. Same-tab navigation to about:settings (BFCache), enable All sites, Back -> must reload fresh
	onUI(t, b, func() { b.navigateInput(b.cur(), "about:settings") })
	waitUntil(t, "on about:settings", func() (ok bool) {
		onUI(t, b, func() { ok = strings.HasPrefix(b.cur().url, "about:settings") && !b.cur().loading })
		return
	})
	_ = engine.SetGPUMode(prof.Prefs(), engine.GPUModeAll)
	before = loads.Load()
	onUI(t, b, func() { b.cur().page.Back() })
	waitUntil(t, "back on shader", func() (ok bool) {
		onUI(t, b, func() { ok = strings.Contains(b.cur().url, "/view/sfscW7") && !b.cur().loading })
		return
	})
	waitCountUI(t, "same-tab BFCache reload", &loads, before+1)
}

func TestGPUReloadUIUnsavedStateInfobar(t *testing.T) {
	if _, forced := engine.GPUEnvOverride(); forced {
		t.Skip("BROWSER_GPU is set")
	}
	var loads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/view/sfscW7" {
			http.NotFound(w, r)
			return
		}
		loads.Add(1)
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(shadertoyWithInputPage))
	}))
	t.Cleanup(srv.Close)

	prof := guiProfile()
	_ = prof.Prefs().Update(func(p *profile.Prefs) { p.JavaScript = true; p.JavaScriptSet = true })
	win := newFancy(900, 600, 1)
	b, done := startMenuUI(t, Config{Window: win, Home: srv.URL + "/view/sfscW7", Profile: prof, Scripting: true, Quiet: true})
	defer quitUI(t, win, done)

	waitUntil(t, "webgl ready", func() bool { return strings.HasPrefix(win.Title(), "shader-form-ready") })
	onUI(t, b, func() { b.jsHintDone() })
	typeInCurrentPageInput(t, b, "in", "unsaved")

	// Enable GPU via slow-3D bar: must NOT reload silently, must show reload infobar.
	onUI(t, b, func() { b.gpuGotHint(b.cur(), engine.GPUHint{Site: "127.0.0.1"}) })
	waitUntil(t, "gpu bar", func() bool { return gpuBarShownNow(t, b) == "127.0.0.1" })
	before := loads.Load()
	gpuBarClick(t, b, win, "allow")
	waitReloadBar(t, b, engine.ReloadReasonGPU)
	time.Sleep(150 * time.Millisecond)
	if loads.Load() != before {
		t.Fatalf("page reloaded silently despite user-typed input (loads %d -> %d)", before, loads.Load())
	}

	// Accessibility tree exposes the reload bar and its Reload button.
	onUI(t, b, func() {
		nodes, _ := b.buildChrome()
		var gotBar, gotBtn bool
		for _, n := range nodes {
			if n.ID == axGPUBar && strings.Contains(n.Name, "GPU") {
				gotBar = true
			}
			if n.ID == axGPUBarAllow && n.Name == "Reload" {
				gotBtn = true
			}
		}
		if !gotBar || !gotBtn {
			t.Errorf("reload bar a11y nodes missing: bar=%v btn=%v", gotBar, gotBtn)
		}
	})

	// Reverting permission hides the reload infobar without reloading.
	_ = engine.SetGPUPermission(prof.PermissionPrefs(), "127.0.0.1", profile.ToggleBlock)
	waitUntil(t, "reload bar hidden after revert", func() bool { return gpuBarShownNow(t, b) == "" })
	if loads.Load() != before {
		t.Fatal("reloaded unexpectedly on revert")
	}

	// Re-enabling shows the reload bar again; clicking Reload reloads the page and hides the bar.
	_ = engine.SetGPUPermission(prof.PermissionPrefs(), "127.0.0.1", profile.ToggleAllow)
	waitReloadBar(t, b, engine.ReloadReasonGPU)
	reloadBarClick(t, b, win, "reload")
	waitCountUI(t, "reload button reloaded page", &loads, before+1)
	waitUntil(t, "reload bar gone after reload", func() bool { return gpuBarShownNow(t, b) == "" })
}

func TestJSToggleUIUnsavedStateInfobar(t *testing.T) {
	var loads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		loads.Add(1)
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(jsWithInputPage))
	}))
	t.Cleanup(srv.Close)

	prof := guiProfile()
	_ = prof.Prefs().Update(func(p *profile.Prefs) { p.JavaScript = true; p.JavaScriptSet = true })
	win := newFancy(900, 600, 1)
	b, done := startMenuUI(t, Config{Window: win, Home: srv.URL + "/", Profile: prof, Scripting: true, Quiet: true})
	defer quitUI(t, win, done)

	waitUntil(t, "js ran", func() bool { return strings.HasPrefix(win.Title(), "js-ran") })
	onUI(t, b, func() { b.jsHintDone() })
	typeInCurrentPageInput(t, b, "in", "typed text")

	// 1. Toolbar JS popup -> Blocked: must NOT reload silently, must show JS reload bar.
	before := loads.Load()
	pickJSTier(t, b, win, "js-block")
	waitReloadBar(t, b, engine.ReloadReasonJS)
	time.Sleep(150 * time.Millisecond)
	if loads.Load() != before {
		t.Fatalf("JS tier toggle reloaded silently despite typed text (loads %d -> %d)", before, loads.Load())
	}

	// Reverting back to Allowed hides the reload bar without reloading.
	pickJSTier(t, b, win, "js-allow")
	waitUntil(t, "JS reload bar hidden on revert", func() bool { return gpuBarShownNow(t, b) == "" })
	if loads.Load() != before {
		t.Fatal("reverting JS tier caused unexpected reload")
	}

	// 2. Site-info popup -> JS toggle off: must NOT reload silently, must show JS reload bar.
	click(win, int(addrX+16), int(tabH+toolH/2))
	var jsRow [2]int
	waitUntil(t, "siteinfo js row", func() bool {
		var ok bool
		onUI(t, b, func() {
			if b.pop.kind != popupSiteInfo {
				return
			}
			items := b.popupItems()
			_, rows := b.popupRect(items)
			for i, it := range items {
				if it.id == "js" {
					jsRow = [2]int{int(rows[i].Min.X + 60), int(rows[i].Min.Y + rows[i].H()/2)}
					ok = true
				}
			}
		})
		return ok
	})
	click(win, jsRow[0], jsRow[1])
	waitReloadBar(t, b, engine.ReloadReasonJS)
	onUI(t, b, func() { b.closePopup() })
	time.Sleep(150 * time.Millisecond)
	if loads.Load() != before {
		t.Fatal("site-info JS toggle reloaded silently despite typed text")
	}

	// Clicking Reload on the bar reloads the page with scripts now blocked.
	reloadBarClick(t, b, win, "reload")
	waitCountUI(t, "reload bar reloaded page", &loads, before+1)
	waitUntil(t, "scripts blocked after reload", func() bool { return strings.HasPrefix(win.Title(), "js-on") })
	waitUntil(t, "reload bar gone", func() bool { return gpuBarShownNow(t, b) == "" })
}

func TestGPUReloadUIBeforeUnloadInfobar(t *testing.T) {
	if _, forced := engine.GPUEnvOverride(); forced {
		t.Skip("BROWSER_GPU is set")
	}
	var loads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/view/sfscW7" {
			http.NotFound(w, r)
			return
		}
		loads.Add(1)
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><title>shader-bu</title>
<button id="b" style="width:100px;height:40px">go</button>
<canvas id="demogl" width="64" height="64"></canvas>
<script>
addEventListener('beforeunload', function(e){ e.preventDefault(); });
var gl = document.getElementById('demogl').getContext('webgl2');
if (gl) { document.title = 'shader-bu-ready'; }
</script>`))
	}))
	t.Cleanup(srv.Close)

	prof := guiProfile()
	_ = prof.Prefs().Update(func(p *profile.Prefs) { p.JavaScript = true; p.JavaScriptSet = true })
	win := newFancy(900, 600, 1)
	b, done := startMenuUI(t, Config{Window: win, Home: srv.URL + "/view/sfscW7", Profile: prof, Scripting: true, Quiet: true})
	defer quitUI(t, win, done)

	waitUntil(t, "webgl ready", func() bool { return strings.HasPrefix(win.Title(), "shader-bu-ready") })
	onUI(t, b, func() { b.jsHintDone() })
	clickPageElement(t, b, "b")

	// Enable GPU globally: must NOT reload silently, must show GPU reload bar.
	before := loads.Load()
	_ = engine.SetGPUMode(prof.Prefs(), engine.GPUModeAll)
	waitReloadBar(t, b, engine.ReloadReasonGPU)
	time.Sleep(150 * time.Millisecond)
	if loads.Load() != before {
		t.Fatalf("reloaded silently despite beforeunload handler (loads %d -> %d)", before, loads.Load())
	}
	// Closing the bar dismisses it without reloading.
	reloadBarClick(t, b, win, "close")
	waitUntil(t, "reload bar closed", func() bool { return gpuBarShownNow(t, b) == "" })
	if loads.Load() != before {
		t.Fatal("closing reload bar caused a reload")
	}
}

func TestJSInfobarUnsavedState(t *testing.T) {
	var loads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		loads.Add(1)
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><title>shell</title><body><noscript>You need to enable JavaScript to run this app.</noscript><input id="in" type="text" style="width:200px;height:30px"><div id="root"></div><script>document.title='RAN';</script></body>`))
	}))
	t.Cleanup(srv.Close)

	prof := guiProfile() // JS blocked by default in guiProfile()
	win := newFancy(900, 600, 1)
	b, done := startMenuUI(t, Config{Window: win, Home: srv.URL + "/", Profile: prof, Scripting: true, Quiet: true})
	defer quitUI(t, win, done)

	waitUntil(t, "shell page", func() bool { return strings.HasPrefix(win.Title(), "shell") })
	onUI(t, b, func() { b.jsHintDone() })
	waitUntil(t, "js bar", func() bool { return jsBarShownNow(t, b) })
	typeInCurrentPageInput(t, b, "in", "keep me")

	before := loads.Load()
	jsBarClick(t, b, win, "always")
	waitReloadBar(t, b, engine.ReloadReasonJS)
	time.Sleep(150 * time.Millisecond)
	if loads.Load() != before {
		t.Fatalf("js infobar Allow reloaded silently despite user-typed input (loads %d -> %d)", before, loads.Load())
	}
	// Clicking Reload reloads with JS now allowed.
	reloadBarClick(t, b, win, "reload")
	waitCountUI(t, "reload bar reloaded", &loads, before+1)
	waitUntil(t, "scripts ran", func() bool { return strings.HasPrefix(win.Title(), "RAN") })
}

func clickPageElement(t *testing.T, b *Browser, id string) {
	t.Helper()
	var p *engine.Page
	onUI(t, b, func() { p = b.cur().page })
	var x, y int
	waitUntil(t, "element layout box "+id, func() (ok bool) {
		p.Do(context.Background(), func(d *engine.Doc) {
			el := d.Document().GetElementByID(id)
			if el == nil {
				return
			}
			if bb, got := d.Layout().BorderBox(el); got {
				x, y = int((bb.Min.X+bb.Max.X)/2), int((bb.Min.Y+bb.Max.Y)/2)
				ok = true
			}
		})
		return
	})
	p.SendInput(platform.MouseEvent{X: x, Y: y, Kind: platform.MouseMove})
	p.SendInput(platform.MouseEvent{X: x, Y: y, Kind: platform.MouseDown, Button: platform.ButtonLeft, Buttons: 1})
	p.SendInput(platform.MouseEvent{X: x, Y: y, Kind: platform.MouseUp, Button: platform.ButtonLeft})
	waitUntil(t, "user activation", func() bool { return p.MayPromptOnClose() })
}

func TestGPUReloadUIDiscardedTabClearsBar(t *testing.T) {
	if _, forced := engine.GPUEnvOverride(); forced {
		t.Skip("BROWSER_GPU is set")
	}
	var loads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/gl":
			loads.Add(1)
			_, _ = w.Write([]byte(`<!doctype html><title>shader-disc</title>
<button id="b" style="width:100px;height:40px">go</button>
<canvas id="demogl" width="64" height="64"></canvas>
<script>
addEventListener('beforeunload', function(e){ e.preventDefault(); });
var gl = document.getElementById('demogl').getContext('webgl2');
if (gl) { document.title = 'shader-disc-ready'; }
</script>`))
		case "/other":
			_, _ = w.Write([]byte(`<!doctype html><title>other</title><p>ok</p>`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	prof := guiProfile()
	_ = prof.Prefs().Update(func(p *profile.Prefs) { p.JavaScript = true; p.JavaScriptSet = true })
	win := newFancy(900, 600, 1)
	b, done := startMenuUI(t, Config{Window: win, Home: srv.URL + "/gl", Profile: prof, Scripting: true, Quiet: true})
	defer quitUI(t, win, done)

	waitUntil(t, "webgl ready", func() bool { return strings.HasPrefix(win.Title(), "shader-disc-ready") })
	onUI(t, b, func() { b.jsHintDone() })
	clickPageElement(t, b, "b")

	var bgTab *tab
	onUI(t, b, func() {
		bgTab = b.cur()
		b.newTab("about:blank")
	})
	waitUntil(t, "switched to second tab", func() (ok bool) {
		onUI(t, b, func() { ok = b.cur() != bgTab })
		return
	})

	// Enable GPU while tab 0 is in the background: queues barReload for bgTab.
	_ = engine.SetGPUMode(prof.Prefs(), engine.GPUModeAll)
	waitUntil(t, "pending reload bar on bgTab", func() (ok bool) {
		onUI(t, b, func() {
			for _, req := range b.gpubar.pending[bgTab] {
				if req.kind == barReload {
					ok = true
				}
			}
		})
		return
	})

	// Discard bgTab (no dirty text inputs, so Memory Saver discards it).
	onUI(t, b, func() {
		if !b.discardTab(bgTab) {
			t.Fatal("discardTab refused background tab")
		}
	})
	waitUntil(t, "bgTab discarded", func() (ok bool) {
		onUI(t, b, func() { ok = bgTab.x.disc != nil })
		return
	})

	// Switch back to bgTab: restores with a fresh page under the new GPU policy.
	before := loads.Load()
	onUI(t, b, func() { b.switchTab(b.tabIndex(bgTab)) })
	waitCountUI(t, "restored tab reloaded", &loads, before+1)
	waitUntil(t, "restored tab ready", func() (ok bool) {
		onUI(t, b, func() { ok = bgTab.x.disc == nil && !bgTab.loading })
		return
	})
	if shown := gpuBarShownNow(t, b); shown != "" {
		t.Fatalf("stale reload bar stuck after discarded tab restored: %q", shown)
	}
}

func TestGPUReloadUIReloadCancelKeepsBar(t *testing.T) {
	if _, forced := engine.GPUEnvOverride(); forced {
		t.Skip("BROWSER_GPU is set")
	}
	var loads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/gl" {
			http.NotFound(w, r)
			return
		}
		loads.Add(1)
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><title>shader-cancel</title>
<button id="b" style="width:100px;height:40px">go</button>
<canvas id="demogl" width="64" height="64"></canvas>
<script>
addEventListener('beforeunload', function(e){ e.preventDefault(); });
var gl = document.getElementById('demogl').getContext('webgl2');
if (gl) { document.title = 'shader-cancel-ready'; }
</script>`))
	}))
	t.Cleanup(srv.Close)

	prof := guiProfile()
	_ = prof.Prefs().Update(func(p *profile.Prefs) { p.JavaScript = true; p.JavaScriptSet = true })
	win := newFancy(900, 600, 1)
	b, done := startMenuUI(t, Config{Window: win, Home: srv.URL + "/gl", Profile: prof, Scripting: true, Quiet: true})
	defer quitUI(t, win, done)

	waitUntil(t, "webgl ready", func() bool { return strings.HasPrefix(win.Title(), "shader-cancel-ready") })
	onUI(t, b, func() { b.jsHintDone() })
	clickPageElement(t, b, "b")

	before := loads.Load()
	_ = engine.SetGPUMode(prof.Prefs(), engine.GPUModeAll)
	waitReloadBar(t, b, engine.ReloadReasonGPU)

	// Clicking Reload opens the beforeunload dialog; canceling it MUST keep the reload bar.
	reloadBarClick(t, b, win, "reload")
	waitUntil(t, "beforeunload dialog", func() (ok bool) {
		onUI(t, b, func() { ok = b.cur().dialog != nil && b.cur().dialog.req.Kind == "beforeunload" })
		return
	})
	onUI(t, b, func() { b.cancelDialog(b.cur()) })
	waitUntil(t, "dialog closed", func() (ok bool) {
		onUI(t, b, func() { ok = b.cur().dialog == nil })
		return
	})
	var barStillShown bool
	onUI(t, b, func() {
		r, shown := b.gpuBarCur()
		barStillShown = shown && r.kind == barReload && r.reason == engine.ReloadReasonGPU
	})
	if !barStillShown {
		t.Fatal("reload bar disappeared before reload committed (after beforeunload Cancel)")
	}
	if loads.Load() != before {
		t.Fatal("page reloaded despite beforeunload Cancel")
	}

	// Clicking Reload again and accepting commits the reload and hides the bar.
	reloadBarClick(t, b, win, "reload")
	waitUntil(t, "second beforeunload dialog", func() (ok bool) {
		onUI(t, b, func() { ok = b.cur().dialog != nil && b.cur().dialog.req.Kind == "beforeunload" })
		return
	})
	onUI(t, b, func() { b.acceptDialog(b.cur()) })
	waitCountUI(t, "reload committed", &loads, before+1)
	waitUntil(t, "reload bar hidden after commit", func() bool { return gpuBarShownNow(t, b) == "" })
}
