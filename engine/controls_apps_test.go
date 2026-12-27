package engine

import (
	"strings"
	"testing"

	"browser/platform"
	"browser/profile"
)

func enableControls(t *testing.T, tp *testPage) {
	t.Helper()
	prof := profile.OpenInMemory()
	t.Cleanup(func() { prof.Close() })
	tp.do(func(d *Doc) {
		if err := prof.Prefs().UpdateSite(profile.SiteKey(d.ds.url), func(s *profile.SiteSettings) { s.ProtectControls = profile.ToggleAllow }); err != nil {
			t.Error(err)
		}
		d.ds.p.cfg.Profile = prof
	})
}

func TestControlsAppPaste(t *testing.T) {
	t.Parallel()
	for _, read := range []string{"getData('text/plain')", "items", "files", "types"} {
		t.Run(read, func(t *testing.T) {
			tp := loadPage(t, `<textarea id=ta style="opacity:0"></textarea><input id=num value="12"><script>
ta.addEventListener("paste",e=>{log(e.clipboardData.getData("text/plain"));e.preventDefault()})
ta.addEventListener("input",()=>log(ta.value))
num.addEventListener("paste",e=>{e.clipboardData.`+read+`;e.preventDefault()})
</script>`)
			enableControls(t, tp)
			tp.do(func(d *Doc) { d.ds.p.cfg.Clipboard = &memClipboard{s: "abc"} })
			tp.click("ta")
			tp.key("v", primaryMod())
			wantJS(t, tp, "L", `["abc"]`)
			tp.click("num")
			tp.key("v", primaryMod())
			wantJS(t, tp, "num.value", `"12"`)
		})
	}
}

func TestControlsAppCopy(t *testing.T) {
	t.Parallel()
	tp := loadPage(t, `<textarea id=ta>raw</textarea><script>
for(let t of ["copy","cut"]) document.addEventListener(t,e=>{e.preventDefault();navigator.clipboard.writeText(t)})
</script>`)
	enableControls(t, tp)
	clip := &memClipboard{}
	tp.do(func(d *Doc) { d.ds.p.cfg.Clipboard = clip })
	tp.click("ta")
	tp.key("a", primaryMod())
	for k, want := range map[string]string{"c": "copy", "x": "cut"} {
		tp.key(k, primaryMod())
		if got := clipOf(tp, clip); got != want {
			t.Errorf("%s wrote %q", want, got)
		}
	}
}

func TestControlsAppMenu(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, css, tag string }{
		{"transition", "#box{opacity:0;pointer-events:none;transition:opacity 1s}#box.open{opacity:1;pointer-events:auto}", "div"},
		{"animation", "@keyframes fade{from{opacity:0}to{opacity:1}}#box{display:none}#box.open{display:block;animation:fade 1s}", "div"},
		{"drag", "#box{display:none}", "div"},
		{"game", "#box{display:none}", "canvas"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tp := loadPage(t, `<style>#box{position:fixed;left:55px;top:55px;width:120px;height:60px;background:red}`+tc.css+`</style><`+tc.tag+` style="height:200px"></`+tc.tag+`><div id=box>menu</div>
<script>document.addEventListener("contextmenu",e=>{log(e.target.localName);e.preventDefault();box.className="open"})</script>`)
			enableControls(t, tp)
			var cr ctxRecorder
			tp.do(func(d *Doc) { d.ds.p.cfg.OnContextMenu = cr.add })
			if tc.name == "drag" {
				tp.SendInput(platform.MouseEvent{X: 50, Y: 50, Kind: platform.MouseDown, Button: platform.ButtonRight, Buttons: 2})
				tp.SendInput(platform.MouseEvent{X: 250, Y: 50, Kind: platform.MouseMove, Buttons: 2})
				tp.SendInput(platform.MouseEvent{X: 250, Y: 50, Kind: platform.MouseUp, Button: platform.ButtonRight})
				tp.idle()
			} else {
				controlsRightClick(tp, 0)
			}
			wantJS(t, tp, "L", `["`+tc.tag+`"]`)
			if _, ok := cr.last(); ok {
				t.Error("browser menu over app")
			}
		})
	}
}

func TestControlsAppSelection(t *testing.T) {
	t.Parallel()
	tp := loadPage(t, `<div style="user-select:none">hello world foo</div><script>document.addEventListener("mousedown",e=>e.preventDefault())</script>`)
	tp.key("k", primaryMod()|platform.ModShift)
	tp.SendInput(platform.MouseEvent{X: 5, Y: 10, Kind: platform.MouseDown, Button: platform.ButtonLeft, Buttons: 1})
	tp.SendInput(platform.MouseEvent{X: 75, Y: 10, Kind: platform.MouseMove, Buttons: 1})
	tp.SendInput(platform.MouseEvent{X: 75, Y: 10, Kind: platform.MouseUp, Button: platform.ButtonLeft})
	tp.idle()
	wantJS(t, tp, "getSelection().toString().length>0", "true")
}

func TestControlsAppKeyboard(t *testing.T) {
	t.Parallel()
	tp := loadPage(t, `<textarea id=ta>selected text</textarea>`)
	var cr ctxRecorder
	tp.do(func(d *Doc) { d.ds.p.cfg.OnContextMenu = cr.add })
	tp.click("ta")
	tp.key("Home", 0)
	tp.key("ArrowRight", platform.ModShift)
	tp.key("ArrowRight", platform.ModShift)
	tp.idle()
	tp.SendInput(platform.MouseEvent{X: 95, Y: 8, Kind: platform.MouseMove})
	tp.key("F10", platform.ModShift)
	tp.idle()
	if m, ok := cr.last(); !ok || m.Selection != "se" || !m.Keyboard || m.Anchor.Y <= 0 {
		t.Errorf("keyboard menu = %+v", m)
	}
}

func TestControlsAppSites(t *testing.T) {
	t.Parallel()
	prof := profile.OpenInMemory()
	defer prof.Close()
	ps := prof.Prefs()
	if ps.For(nil).ProtectControls {
		t.Error("recovery enabled by default")
	}
	if err := ps.UpdateSite("example.org", func(s *profile.SiteSettings) { s.ProtectControls = profile.ToggleAllow }); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(renderSites(&SettingsContext{Prefs: ps})), "Protect right-click") {
		t.Error("site exception invisible")
	}
}
