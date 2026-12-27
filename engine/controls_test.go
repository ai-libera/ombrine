package engine

import (
	"testing"

	"browser/platform"
)

func controlsRightClick(tp *testPage, mods platform.Mods) {
	tp.SendInput(platform.MouseEvent{X: 50, Y: 50, Kind: platform.MouseDown, Button: platform.ButtonRight, Buttons: 2, Mods: mods})
	tp.SendInput(platform.MouseEvent{X: 50, Y: 50, Kind: platform.MouseUp, Button: platform.ButtonRight, Mods: mods})
	tp.idle()
}

func TestUserControlsMenu(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, script string
		want         bool
	}{
		{"blocked", "", true},
		{"immediate", "box.style.display='block'", false},
		{"frame", "requestAnimationFrame(()=>box.style.display='block')", false},
		{"distant", "box.style.left='500px';box.style.display='block'", true},
		{"capture", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tp := loadPage(t, `<div id=area style="height:200px"></div><div id=box style="display:none;position:fixed;left:55px;top:55px;width:120px;height:60px;background:red">menu</div>
<script>document.addEventListener("contextmenu",e=>{e.preventDefault();`+tc.script+`})</script>`)
			enableControls(t, tp)
			if tc.name == "capture" {
				tp.Eval(`area.addEventListener("pointerdown",e=>area.setPointerCapture(e.pointerId))`)
				tp.idle()
			}
			var cr ctxRecorder
			tp.do(func(d *Doc) { d.ds.p.cfg.OnContextMenu = cr.add })
			controlsRightClick(tp, 0)
			if _, got := cr.last(); got != tc.want {
				t.Errorf("browser menu = %v", got)
			}
		})
	}
}

func TestUserControlsShift(t *testing.T) {
	t.Parallel()
	tp := loadPage(t, `<div style="height:200px"></div><script>
for (let t of ["contextmenu","keydown"]) document.addEventListener(t,e=>{log(t);e.preventDefault()})</script>`)
	var cr ctxRecorder
	tp.do(func(d *Doc) { d.ds.p.cfg.OnContextMenu = cr.add })
	controlsRightClick(tp, platform.ModShift)
	tp.key("F10", platform.ModShift)
	tp.key("ContextMenu", platform.ModShift)
	wantJS(t, tp, "L", `[]`)
	cr.mu.Lock()
	defer cr.mu.Unlock()
	if len(cr.m) != 3 {
		t.Errorf("got %d menus", len(cr.m))
	}
}

func TestUserControlsCopy(t *testing.T) {
	t.Parallel()
	tp := loadPage(t, `<textarea id=ta>original</textarea><script>
for(let t of ["copy","cut"]) document.addEventListener(t,e=>e.preventDefault())</script>`)
	clip := &memClipboard{}
	tp.do(func(d *Doc) { d.ds.p.cfg.Clipboard = clip })
	enableControls(t, tp)
	tp.click("ta")
	tp.key("a", primaryMod())
	tp.key("c", primaryMod())
	if got := clipOf(tp, clip); got != "original" {
		t.Errorf("blocked copy = %q", got)
	}
	tp.Eval(`ta.addEventListener("copy",e=>e.clipboardData.setData("text/plain","custom"),{once:true})`)
	tp.idle()
	tp.key("c", primaryMod())
	if got := clipOf(tp, clip); got != "custom" {
		t.Errorf("custom copy = %q", got)
	}
	tp.Eval(`ta.addEventListener("copy",e=>{e.clipboardData.setData("text/plain","x");e.clipboardData.clearData()},{once:true})`)
	tp.idle()
	tp.key("c", primaryMod())
	if got := clipOf(tp, clip); got != "custom" {
		t.Errorf("cleared copy = %q", got)
	}
	tp.key("x", primaryMod())
	if got := clipOf(tp, clip); got != "original" {
		t.Errorf("blocked cut = %q", got)
	}
	wantJS(t, tp, "ta.value", `"original"`)
}

func TestUserControlsPaste(t *testing.T) {
	t.Parallel()
	tp := loadPage(t, `<input type=password id=pw><div id=editor contenteditable>abc</div>
<script>document.addEventListener("paste",e=>e.preventDefault())
pw.addEventListener("input",e=>log(e.inputType))</script>`)
	tp.do(func(d *Doc) { d.ds.p.cfg.Clipboard = &memClipboard{s: "secret"} })
	enableControls(t, tp)
	tp.click("pw")
	tp.key("v", primaryMod())
	wantJS(t, tp, "[pw.value,L]", `["secret",["insertFromPaste"]]`)
	tp.Eval(`pw.addEventListener("paste",e=>pw.value="handled")`)
	tp.idle()
	tp.key("v", primaryMod())
	wantJS(t, tp, "pw.value", `"handled"`)
	tp.click("editor")
	tp.key("v", primaryMod())
	wantJS(t, tp, "editor.textContent", `"abc"`)
}

func TestUserControlsSelection(t *testing.T) {
	t.Parallel()
	tp, _ := loadTouchSelPage(t, `<div style="user-select:none">hello world</div>
<script>document.addEventListener("selectstart",e=>e.preventDefault())</script>`)
	if tp.longPress(15, 10) != TouchPressNone {
		t.Error("selection already enabled")
	}
	tp.key("k", primaryMod()|platform.ModShift)
	if tp.longPress(15, 10) != TouchPressSelection {
		t.Error("selection blocked")
	}
	tp.Reload()
	tp.idle()
	if tp.longPress(15, 10) != TouchPressNone {
		t.Error("selection persisted after reload")
	}
}

func TestUserControlsSynthetic(t *testing.T) {
	t.Parallel()
	tp := loadPage(t, `<textarea id=ta>original</textarea>`)
	clip := &memClipboard{s: "outside"}
	var cr ctxRecorder
	tp.do(func(d *Doc) { d.ds.p.cfg.Clipboard = clip; d.ds.p.cfg.OnContextMenu = cr.add })
	enableControls(t, tp)
	tp.click("ta")
	tp.Eval(`ta.select();
for(let t of ["contextmenu","copy","cut","paste","keydown"]){
 ta.addEventListener(t,e=>e.preventDefault())
 ta.dispatchEvent(new Event(t,{bubbles:true,cancelable:true}))
}
ta.dispatchEvent(new KeyboardEvent("keydown",{key:"F10",shiftKey:true,bubbles:true}))`)
	wantJS(t, tp, "ta.value", `"original"`)
	if _, ok := cr.last(); ok || clipOf(tp, clip) != "outside" {
		t.Error("synthetic event ran a browser action")
	}
}
