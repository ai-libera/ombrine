package engine

import (
	"testing"

	"browser/platform"
	"browser/profile"
)

func TestUserControlsException(t *testing.T) {
	t.Parallel()
	s := newServer(t, map[string]string{"/p": `<!doctype html><body><textarea id=ta>stay</textarea><script>
for(let t of ["contextmenu","paste","copy","cut"]) document.addEventListener(t,e=>e.preventDefault())</script></body>`})
	var cr ctxRecorder
	clip := &memClipboard{s: "outside"}
	prof := profile.OpenInMemory()
	t.Cleanup(func() { prof.Close() })
	tp := newWebPage(t, withProfile(prof), func(c *Config) { c.Clipboard = clip; c.OnContextMenu = cr.add })
	tp.load(s.URL + "/p")

	tp.click("ta")
	tp.key("a", primaryMod())
	tp.key("c", primaryMod())
	tp.key("x", primaryMod())
	tp.key("v", primaryMod())
	wantJS(t, tp, "ta.value", `"stay"`)
	if clipOf(tp, clip) != "outside" {
		t.Error("clipboard changed")
	}
	controlsRightClick(tp, 0)
	if _, ok := cr.last(); ok {
		t.Error("cancellation ignored")
	}
	controlsRightClick(tp, platform.ModShift)
	if _, ok := cr.last(); !ok {
		t.Error("explicit bypass unavailable")
	}
}

func TestUserControlsPhoneMenu(t *testing.T) {
	t.Parallel()
	tp, _ := loadTouchSelPage(t, `<a href="/" style="display:block;height:100px" oncontextmenu="event.preventDefault()">link</a>`)
	enableControls(t, tp)
	if tp.longPress(20, 30) != TouchPressMenu {
		t.Error("link menu blocked")
	}
}

func TestUserControlsMenuSelection(t *testing.T) {
	t.Parallel()
	tp := loadPage(t, `<p style="user-select:none">article</p><script>document.addEventListener("copy",e=>e.preventDefault())</script>`)
	enableControls(t, tp)
	var cr ctxRecorder
	clip := &memClipboard{}
	tp.do(func(d *Doc) { d.ds.p.cfg.OnContextMenu = cr.add; d.ds.p.cfg.Clipboard = clip })
	controlsRightClick(tp, platform.ModShift)
	m, ok := cr.last()
	if !ok {
		t.Fatal("missing menu")
	}
	tp.ContextCommand(m.ID, CmdAllowSelection, "")
	tp.key("a", primaryMod())
	tp.key("c", primaryMod())
	if got := clipOf(tp, clip); got != "article" {
		t.Errorf("article copy = %q", got)
	}
}

func TestUserControlsPhoneSelection(t *testing.T) {
	t.Parallel()
	tp, _ := loadTouchSelPage(t, `<div style="user-select:none">hello world</div>
<script>for(let t of ["selectstart","contextmenu"])document.addEventListener(t,e=>e.preventDefault())</script>`)
	if tp.longPress(15, 10) != TouchPressNone {
		t.Error("page restriction ignored by default")
	}
	tp.AllowSelection()
	if tp.longPress(15, 10) != TouchPressSelection {
		t.Error("phone command failed to select plain text")
	}
}
