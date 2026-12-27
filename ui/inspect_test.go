package ui

import (
	"context"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"browser/dom"
	"browser/engine"
	"browser/platform"
	"browser/profile"
)

// TestUIInspectConsole: F12 opens a dock, which can move to a tab.
// F12 switches back from the standalone tab; it shows what the page logs from then on;
// Ctrl+Shift+I does the same; the context menu offers Inspect; a console
// only sees tabs of its own profile.
func TestUIInspectConsole(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<title>P</title><p id=x>page</p><script>console.log('before the console')</script>`)
	}))
	defer srv.Close()
	h := startUI(t, srv.URL+"/p")
	h.waitTitle("P")
	var page *tab
	h.call(func() { page = h.b.cur() })

	h.key("F12", "", 0)
	var dock *inspectDock
	var top, full int
	waitUntil(t, "docked console", func() bool {
		h.call(func() { dock = h.b.activeDock(); top = h.b.dockRect().Min.Y; full = h.b.h - h.b.ch })
		return dock != nil
	})
	h.call(func() {
		if h.b.cur() != page || len(h.b.tabs) != 1 {
			t.Error("dock changed tabs")
		}
		if _, height := h.b.pageSize(); height >= full {
			t.Error("dock did not resize the page")
		}
	})
	page.page.Eval(`console.warn('logged in dock')`)
	waitUntil(t, "message shown in dock", func() bool {
		var found bool
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		return dock.page.Do(ctx, func(d *engine.Doc) {
			if body := d.Document().Body(); body != nil {
				found = strings.Contains(body.TextContent(), "logged in dock")
			}
		}) && found
	})
	if dir := os.Getenv("UI_SHOT_DIR"); dir != "" {
		time.Sleep(300 * time.Millisecond)
		if f, err := os.Create(filepath.Join(dir, "inspect-dock.png")); err == nil {
			_ = png.Encode(f, h.win.Image())
			f.Close()
		}
	}
	h.win.Inject(platform.MouseEvent{X: 400, Y: top + 10, Kind: platform.MouseDown, Button: platform.ButtonLeft, Buttons: platform.ButtonsLeft})
	h.win.Inject(platform.MouseEvent{X: 400, Y: top - 40, Kind: platform.MouseMove, Buttons: platform.ButtonsLeft})
	h.win.Inject(platform.MouseEvent{X: 400, Y: top - 40, Kind: platform.MouseUp, Button: platform.ButtonLeft})
	waitUntil(t, "splitter moved", func() bool {
		var moved bool
		h.call(func() { moved = h.b.dockRect().Min.Y == top-50 })
		return moved
	})
	h.clickAt(40, top-40)
	var insp *tab
	waitUntil(t, "console tab", func() bool {
		var c *tab
		h.call(func() {
			if x := h.b.cur(); x != page && len(h.b.tabs) == 2 && h.b.tabIndex(x) == 1 {
				c = x
			}
		})
		if c != nil && strings.HasPrefix(h.committed(c), "about:inspect?tab=") {
			insp = c
		}
		return insp != nil
	})
	h.call(func() {
		if page.dock != nil {
			t.Error("dock still present after opening tab")
		}
	})
	body := func() string {
		var s string
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		insp.page.Do(ctx, func(d *engine.Doc) {
			if b := d.Document().Body(); b != nil {
				s = b.TextContent()
			}
		})
		return s
	}
	waitUntil(t, "console of P", func() bool { return strings.Contains(body(), "P ·") && strings.Contains(body(), "logged in dock") })
	page.page.Eval(`console.warn('logged after opening')`)
	waitUntil(t, "message shown", func() bool { return strings.Contains(body(), "logged after opening") })
	if dir := os.Getenv("UI_SHOT_DIR"); dir != "" {
		time.Sleep(500 * time.Millisecond)
		if f, err := os.Create(filepath.Join(dir, "inspect-console.png")); err == nil {
			_ = png.Encode(f, h.win.Image())
			f.Close()
		}
	}

	// F12 again: back to the page; Ctrl+Shift+I: to the console
	h.key("F12", "", 0)
	waitUntil(t, "back to the page", func() bool { ok := false; h.call(func() { ok = h.b.cur() == page }); return ok })
	if accelMod() == platform.ModMeta { // ⌘⌥I (by key code)
		h.win.Inject(platform.KeyEvent{Key: "ˆ", Code: "KeyI", Mods: platform.ModMeta | platform.ModAlt, Down: true})
		h.win.Inject(platform.KeyEvent{Key: "ˆ", Code: "KeyI", Mods: platform.ModMeta | platform.ModAlt})
	} else {
		h.key("I", "I", platform.ModCtrl|platform.ModShift)
	}
	waitUntil(t, "console again", func() bool { ok := false; h.call(func() { ok = h.b.cur() == insp && len(h.b.tabs) == 2 }); return ok })

	// the context menu's last entry
	var last menuEntry
	h.call(func() {
		es := h.b.pageMenuEntries(page, engine.ContextMenu{ID: 1, PageURL: srv.URL + "/p"})
		last = es[len(es)-1]
	})
	if last.label != "Inspect" || last.act == nil {
		t.Errorf("last context menu entry %q", last.label)
	}

	// profile isolation and the shared recorder
	inspReg.mu.Lock()
	e := inspReg.tabs[page]
	inspReg.mu.Unlock()
	if e == nil || !inspectKeeps(e.rec) {
		t.Fatal("the console's recorder is not kept attached")
	}
	if (inspectHost{prof: &profile.Profile{}}).InspectTab(e.id) != nil {
		t.Error("a console of another profile sees the tab")
	}
	if (inspectHost{prof: e.prof}).InspectTab(e.id) == nil {
		t.Error("the console does not see its tab")
	}
	if tabRecorder(page) != e.rec {
		t.Error("the agent control would get another recorder")
	}
	// Choosing Inspect in the original tab should select the element
	// without replacing the inspector document, just as in the dock.
	h.call(func() { h.b.switchTab(h.b.tabIndex(page)) })
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	var ref string
	found := page.page.Do(ctx, func(d *engine.Doc) { ref = d.AgentRef(d.Document().GetElementByID("x")) })
	cancel()
	if !found || ref == "" {
		t.Fatal("could not resolve paragraph")
	}
	inspectorGen := insp.page.AgentGeneration()
	h.call(func() { h.b.showInspector(page, ref, true) })
	waitUntil(t, "selected element in tab", func() bool { return strings.Contains(body(), "p#x") })
	if insp.page.AgentGeneration() != inspectorGen {
		t.Error("selecting a new element reloaded the inspector tab")
	}
	// closing the page forgets it; the console says so
	h.call(func() { h.b.closeTab(h.b.tabIndex(page)) })
	waitUntil(t, "closed", func() bool { return strings.Contains(body(), "inspected tab was closed") })
	inspReg.mu.Lock()
	_, still := inspReg.tabs[page]
	inspReg.mu.Unlock()
	if still {
		t.Error("closed tab still registered")
	}
}

// TestInspectShortcutKeys: the shortcut table keeps F12 and
// Ctrl+Shift+I for the console only.
func TestInspectShortcutKeys(t *testing.T) {
	b := &Browser{}
	for _, c := range []struct {
		e    platform.KeyEvent
		want bool
	}{
		{platform.KeyEvent{Key: "F12", Down: true}, true},
		{platform.KeyEvent{Key: "F12", Mods: platform.ModShift, Down: true}, false},
		{platform.KeyEvent{Key: "i", Down: true}, false},
		{platform.KeyEvent{Key: "i", Mods: platform.ModCtrl, Down: true}, false},
	} {
		if got := b.inspectShortcut(c.e); got != c.want {
			t.Errorf("%+v: %v, want %v", c.e, got, c.want)
		}
	}
}

// A panel belongs to its target. Its keyboard input must not reach
// listeners on the page, even when the page itself has focusable fields.
func TestUIInspectDockInput(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<title>Dock</title><input autofocus><script>window.onkeydown = e => { if (e.key === "q") document.title = "page key" }</script>`)
	}))
	defer srv.Close()
	h := startUI(t, srv.URL)
	h.waitTitle("Dock")
	var target *tab
	var d *inspectDock
	var x, y int
	h.call(func() {
		target = h.b.cur()
		h.b.toggleInspector()
		d = target.dock
		x, y = h.b.dockBody().Min.X, h.b.dockBody().Min.Y
	})
	if d == nil {
		t.Fatal("missing dock")
	}
	var cx, cy int
	waitUntil(t, "console input", func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		var ix, iy int
		if !d.page.Do(ctx, func(doc *engine.Doc) {
			if doc.Document() == nil {
				return
			}
			n := doc.Document().GetElementByID("src")
			if n == nil || n.HasAttribute("disabled") {
				return
			}
			if box, ok := doc.Layout().BorderBox(n); ok {
				ix = int(box.Min.X + box.W()/2)
				iy = int(box.Min.Y + box.H()/2)
			}
		}) || ix <= 0 || iy <= 0 {
			return false
		}
		cx, cy = x+ix, y+iy
		return true
	})
	time.Sleep(600 * time.Millisecond) // Internal pages reject activation within 500 ms of display.
	h.clickAt(cx, cy)
	// Paste a prefix through the dock's context menu. A command sent to
	// the inspected page instead would leave an invalid console expression.
	if err := h.win.WriteClipboard("document."); err != nil {
		t.Fatal(err)
	}
	h.win.Inject(platform.MouseEvent{X: cx, Y: cy, Kind: platform.MouseDown, Button: platform.ButtonRight, Buttons: 2})
	h.win.Inject(platform.MouseEvent{X: cx, Y: cy, Kind: platform.MouseUp, Button: platform.ButtonRight})
	waitUntil(t, "dock edit menu", func() bool { return len(menuLabels(t, h.b)) > 0 })
	wantLabels(t, "dock", menuLabels(t, h.b), "Copy", "Cut", "Paste", "Select all")
	h.call(func() {
		for _, e := range h.b.fx.menu.entries {
			if e.label == "Paste" && !e.disabled {
				h.b.closeMenus()
				e.act()
				return
			}
		}
		t.Error("no enabled Paste command")
	})
	waitUntil(t, "paste into console", func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		var pasted bool
		return d.page.Do(ctx, func(doc *engine.Doc) {
			n := doc.Document().GetElementByID("src")
			pasted = n != nil && n.Value() == "document."
		}) && pasted
	})
	for _, r := range `title='query'` {
		h.key(string(r), string(r), 0)
	}
	h.key("Enter", "", 0)
	h.waitTitle("query")
	// Cycle from the dock to the address bar and back to the page.
	h.key("F6", "", 0)
	waitUntil(t, "address bar", func() bool {
		var focused bool
		h.call(func() { focused = h.b.addrFocus && !d.focus })
		return focused
	})
	h.key("F6", "", 0)
	h.key("q", "q", 0)
	h.waitTitle("page key") // now deliberately delivered to the inspected page
	h.key("F6", "", 0)
	waitUntil(t, "dock focus", func() bool {
		var focused bool
		h.call(func() { focused = h.b.dockFocused() && !h.b.addrFocus })
		return focused
	})
	h.call(func() {
		other := h.b.newTab("about:blank")
		if h.b.activeDock() != nil || !d.hidden {
			t.Error("dock visible in other tab")
		}
		h.b.closeTab(h.b.tabIndex(other))
		if h.b.activeDock() != d || d.hidden {
			t.Error("dock did not come back")
		}
	})
	h.key("F12", "", 0)
	waitUntil(t, "dock closed", func() bool {
		var closed bool
		h.call(func() { _, height := h.b.pageSize(); closed = target.dock == nil && height == h.b.h-h.b.ch })
		return closed
	})
}

func TestUIInspectDockDragAndTheme(t *testing.T) {
	h := startUI(t, "about:blank")
	var d *inspectDock
	waitUntil(t, "blank tab", func() bool {
		var ok bool
		h.call(func() { ok = canInspect(h.b.cur()) })
		return ok
	})
	h.call(func() {
		b := h.b
		b.vtApply(vtabsPrefs{On: true, Width: 180})
		b.toggleInspector()
		d = b.activeDock()
		if d == nil {
			return
		}
		r := b.dockRect()
		x, y := r.Min.X+r.Dx()/2, r.Min.Y+10
		for _, body := range []bool{false, true} {
			if body {
				y = b.dockBody().Min.Y + 15
			}
			b.handleMouse(platform.MouseEvent{X: x, Y: y, Kind: platform.MouseDown, Button: platform.ButtonLeft, Buttons: platform.ButtonsLeft})
			if body && !d.capture || !body && !d.drag {
				t.Error("did not capture mouse")
			}
			b.handleMouse(platform.MouseEvent{X: 20, Y: y, Kind: platform.MouseUp, Button: platform.ButtonLeft})
			if d.capture || d.drag {
				t.Error("release in vertical tabs did not end capture")
			}
		}
	})
	if d == nil {
		t.Fatal("dock not opened")
	}
	for _, scheme := range []platform.ColorScheme{platform.ColorSchemeDark, platform.ColorSchemeLight} {
		h.win.SetColorScheme(scheme)
		waitUntil(t, "theme change in dock", func() bool {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			var dark bool
			return d.page.Do(ctx, func(doc *engine.Doc) { dark = doc.PrefersDark() }) && dark == (scheme == platform.ColorSchemeDark)
		})
	}
}

// Hit the actual button in the dock after the internal page's protection
// against clicks on newly displayed or moved controls has elapsed.
func (h *uiHarness) clickInspectButton(dock *inspectDock, value string) {
	t := h.t
	t.Helper()
	var x, y int
	h.call(func() { x, y = h.b.dockBody().Min.X, h.b.dockBody().Min.Y })
	var cx, cy int
	waitUntil(t, value, func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		var ix, iy int
		if !dock.page.Do(ctx, func(d *engine.Doc) {
			if d.Document() == nil {
				return
			}
			d.Document().Walk(func(n *dom.Node) bool {
				if n.IsHTMLElement("button") && n.GetAttr("value") == value {
					if box, ok := d.Layout().BorderBox(n); ok {
						ix = int(box.Min.X + box.W()/2)
						iy = int(box.Min.Y + box.H()/2)
					}
					return false
				}
				return true
			})
		}) || ix <= 0 || iy <= 0 {
			return false
		}
		cx, cy = x+ix, y+iy
		return true
	})
	time.Sleep(600 * time.Millisecond)
	h.clickAt(cx, cy)
}

// Real pointer events cross the dock boundary twice per hit. Resuming
// must leave both the inspected button and the dock usable.
func TestUIInspectBreakpoint(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!doctype html><title>Clicks 0</title>
<button style="width:160px;height:60px">Click</button><script>
let count = 0;
document.querySelector("button").onclick = function click() {
  debugger;
  document.title = "Clicks " + (++count);
}
</script>`)
	}))
	defer srv.Close()
	h := startUI(t, srv.URL)
	h.waitTitle("Clicks 0")
	h.key("F12", "", 0)
	var dock *inspectDock
	waitUntil(t, "F12 dock", func() bool {
		h.call(func() { dock = h.b.activeDock() })
		return dock != nil
	})
	expect := func(text string) {
		t.Helper()
		waitUntil(t, text, func() bool {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			found := false
			return dock.page.Do(ctx, func(d *engine.Doc) {
				if e := d.Document().GetElementByID("debug"); e != nil {
					found = strings.Contains(e.TextContent(), text)
				}
			}) && found
		})
	}
	h.clickInspectButton(dock, "debug")
	expect("Capture up to")
	h.clickInspectButton(dock, "pause")
	expect("Breakpoint on debugger;")
	x, y := h.pagePt(50, 25)
	h.clickAt(int(x), int(y))
	expect("Hits 1")
	h.clickInspectButton(dock, "resume")
	h.waitTitle("Clicks 1")
	h.clickAt(int(x), int(y))
	expect("Hits 2")
	h.clickInspectButton(dock, "remove")
	h.waitTitle("Clicks 2")
	h.clickAt(int(x), int(y))
	h.waitTitle("Clicks 3")
}

// The normal UI grants the target a recorder before the first script
// runs. Exercise that path through F12, including a lazy function which
// has already been called by the time the developer opens the dock.
func TestUIInspectEngine(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><title>Loading</title>
<style>#card{background:#d3e3fd;width:218px;height:42px;unsupported-ice:1;opacity:.8}</style>
<div id="card">Example</div>
<script>
function discount(n) { return n * 0.75 }
document.title = 'Total ' + discount(80);
</script>`)
	}))
	defer srv.Close()
	h := startUI(t, srv.URL)
	h.waitTitle("Total 60")
	h.key("F12", "", 0)
	var dock *inspectDock
	waitUntil(t, "F12 dock", func() bool {
		h.call(func() { dock = h.b.activeDock() })
		return dock != nil
	})
	for _, panel := range []struct{ button, content string }{
		{"engine", "218 × 42"},
		{"paint", "opacity=0.8"},
		{"bytecode", "discount(80)"},
		{"budgets", "Decoded images"},
		{"diagnostics", "unsupported-ice"},
		{"gc", "Peak JS estimate"},
	} {
		h.clickInspectButton(dock, panel.button)
		waitUntil(t, "dock showing "+panel.content, func() bool {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			var ok bool
			return dock.page.Do(ctx, func(d *engine.Doc) {
				if d.Document() != nil {
					if e := d.Document().GetElementByID("engine"); e != nil {
						ok = strings.Contains(e.TextContent(), panel.content)
					}
				}
			}) && ok
		})
		if dir := os.Getenv("UI_SHOT_DIR"); dir != "" {
			time.Sleep(300 * time.Millisecond)
			if f, err := os.Create(filepath.Join(dir, "inspect-dock-"+panel.button+".png")); err == nil {
				_ = png.Encode(f, h.win.Image())
				f.Close()
			}
		}
	}
	h.key("F12", "", 0)
	waitUntil(t, "dock closed", func() bool {
		var closed bool
		h.call(func() { closed = h.b.activeDock() == nil && h.b.cur().title == "Total 60" })
		return closed
	})
}
