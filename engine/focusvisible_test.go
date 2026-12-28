// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"net/url"
	"testing"
	"time"

	"browser/dom"
	"browser/platform"
)

const focusVisiblePage = `<body style="margin:0"><style>* {display:block; height:24px; width:200px} script, style, head, dialog:not([open]) {display:none}</style>
<div id=plain>plain</div>
<div id=box tabindex=0>box</div>
<button id=btn>button</button>
<input id=field>
<input id=date type=date>
<div id=ce contenteditable>edit</div>
<label id=label for=check>label</label><input id=check type=checkbox>
<dialog id=dlg><button id=inner>ok</button></dialog>
<script>
function f(id, o) { document.getElementById(id).focus(o) }
function state() {
	var a = document.activeElement;
	document.title = a.id + " " + a.matches(":focus-visible");
}
</script>`

// :focus-visible after focus() follows how the user last moved around.
func TestFocusVisibleScriptFocus(t *testing.T) {
	tp := newTestPage(t, false, func(c *Config) { c.ScriptingEnabled = true })
	load := func() {
		t.Helper()
		tp.load("data:text/html," + url.PathEscape(focusVisiblePage))
	}
	check := func(what, id string, want bool) {
		t.Helper()
		var got string
		var vis bool
		tp.do(func(d *Doc) {
			if f := d.Document().Focused(); f != nil {
				got, vis = f.ID(), f.HasState(dom.StateFocusVisible)
			}
		})
		if got != id || vis != want {
			t.Errorf("%s: focused %q visible=%v, want %q visible=%v", what, got, vis, id, want)
		}
	}
	js := func(code string) {
		t.Helper()
		tp.Eval(code)
		tp.idle()
	}
	click := func(id string) {
		t.Helper()
		tp.click(id)
		tp.idle()
	}

	load()
	for _, id := range []string{"box", "btn", "field", "date", "ce", "check"} {
		js("f('" + id + "')")
		check("nothing done by the user yet", id, true)
	}
	js("document.activeElement.blur()")
	click("plain") // nothing focusable
	js("f('box')")
	check("after a click that focused nothing", "box", true)

	load()
	click("btn")
	check("click on a button", "btn", false)
	js("f('box')")
	check("focus() after a click on a button", "box", false)
	js("f('field')")
	check("focus() of a text field after a click", "field", true)
	js("f('date')")
	check("focus() of a date field after a click", "date", true)
	js("f('ce')")
	check("focus() of editable text after a click", "ce", true)
	js("f('box')")
	check("focus() after a script-focused text field", "box", false)

	load()
	click("field")
	check("click on a text field", "field", true)
	js("f('box')")
	check("focus() after a click on a text field", "box", false)
	js("document.activeElement.blur(); f('btn')")
	check("focus() after blur after a click", "btn", false)

	// Modifiers and shortcuts are not keyboard navigation; other keys are.
	tp.key("Shift", platform.ModShift)
	tp.key("c", platform.ModCtrl)
	tp.idle()
	js("f('box')")
	check("focus() after a shortcut", "box", false)
	tp.key("ArrowRight", 0)
	tp.idle()
	js("f('btn')")
	check("focus() after a key press", "btn", true)

	load()
	click("label")
	check("click on a label", "check", false)
	js("f('box')")
	check("focus() after a click on a label", "box", false)
	load()
	js("document.getElementById('label').click()")
	check("label.click() from script", "check", true)
	// which does not restore the indication a pointer ended
	load()
	click("btn")
	js("document.getElementById('label').click()")
	js("f('btn')")
	check("focus() after label.click() from script", "btn", false)

	// A dialog's focusing steps follow the same rule.
	load()
	js("document.getElementById('btn').onclick = () => document.getElementById('dlg').showModal()")
	click("btn")
	check("dialog opened by a click", "inner", false)
	load()
	js("document.getElementById('dlg').showModal()")
	check("dialog opened by script", "inner", true)

	// FocusOptions.focusVisible holds for its own focus change only.
	load()
	js("f('field', {focusVisible: false})")
	check("focusVisible:false on a text field", "field", false)
	js("f('box')")
	check("focus() after focusVisible:false", "box", true)

	load()
	click("btn")
	js("f('box', {focusVisible: true})")
	check("focusVisible:true", "box", true)
	js("f('btn')")
	check("focus() after focusVisible:true", "btn", false)
	js("f('box')")
	js("f('box', {focusVisible: true})")
	check("focusVisible:true on the focused element", "box", false)

	// A blur handler's focus() does not ring what the pointer clicked.
	load()
	js("f('box'); document.getElementById('box').onblur = () => f('field', {focusVisible: true})")
	click("btn")
	check("click while a blur handler asks for a ring", "btn", false)

	// A label activated by the keyboard or assistive technology.
	load()
	click("btn")
	tp.do(func(d *Doc) { d.ds.syntheticClick(d.Document().GetElementByID("label")) })
	tp.idle()
	check("label activated without a pointer", "check", true)

	// A throwing option getter fails focus() and moves nothing.
	load()
	click("btn")
	js("try { f('box', {get focusVisible() { throw new Error('x') }}) } catch (e) { document.body.dataset.threw = e.message }")
	check("throwing focusVisible getter", "btn", false)
	tp.do(func(d *Doc) {
		if got := d.Document().Body().GetAttr("data-threw"); got != "x" {
			t.Errorf("throwing focusVisible getter: caught %q, want x", got)
		}
	})
}

// Every way a mouse or a finger focuses an element ends the indication for
// later focus() calls.
func TestFocusVisibleAfterPointerFocus(t *testing.T) {
	const page = `<body style="margin:0"><style>* {display:block; height:24px; width:200px} script, style, head {display:none}</style>
<button id=btn>button</button>
<input id=field value="some words">
<div id=ce contenteditable>editable words</div>
<input id=range type=range>
<iframe id=frame srcdoc="<p>x</p>"></iframe>`
	tp := newTestPage(t, false, func(c *Config) {
		c.ScriptingEnabled = true
		c.OnContextMenu = func(ContextMenu) {}
	})
	el := func(d *Doc, id string) *dom.Node { return d.Document().GetElementByID(id) }
	longPress := func(id string) {
		x, y := tp.center(id)
		select {
		case <-tp.TouchLongPress(x, y, 0):
		case <-time.After(testTimeout):
			t.Fatal("no long press answer")
		}
	}
	in := func(f func(d *Doc)) func() { return func() { tp.do(f) } }
	for _, tc := range []struct {
		name string
		act  func()
	}{
		{"click on the focused element", func() {
			tp.Eval("document.getElementById('btn').focus()")
			tp.idle()
			tp.click("btn")
		}},
		{"range press", func() { tp.click("range") }},
		{"click in a frame", func() { tp.click("frame") }},
		{"context menu on a field", in(func(d *Doc) { d.ds.openContextMenu(el(d, "field")) })},
		{"context menu on editable text", in(func(d *Doc) { d.ds.openContextMenu(el(d, "ce")) })},
		{"context menu command", in(func(d *Doc) {
			d.ds.ctxMenu.node = el(d, "field")
			d.ds.contextCommand(CmdSelectAll, "")
		})},
		{"drop on a field", in(func(d *Doc) { d.ds.dndInsert(el(d, "field"), "x") })},
		{"drop on editable text", in(func(d *Doc) { d.ds.dndInsert(el(d, "ce"), "x") })},
		{"long press on a field", func() { longPress("field") }},
		{"long press on editable text", func() { longPress("ce") }},
	} {
		tp.load("data:text/html," + url.PathEscape(page))
		tc.act()
		tp.idle()
		tp.Eval("document.activeElement.blur(); document.getElementById('btn').focus()")
		tp.idle()
		tp.do(func(d *Doc) {
			f := d.Document().Focused()
			if f == nil || f.ID() != "btn" || f.HasState(dom.StateFocusVisible) {
				t.Errorf("%s: then focus() on a button: want it focused without :focus-visible, got %v", tc.name,
					f != nil && f.HasState(dom.StateFocusVisible))
			}
		})
	}
}

func TestFocusVisibleAutofocus(t *testing.T) {
	tp := newTestPage(t, false)
	tp.load("data:text/html," + url.PathEscape(`<button id=b autofocus>b</button>`))
	tp.waitFor("autofocus", func(d *Doc) bool {
		f := d.Document().Focused()
		return f != nil && f.ID() == "b"
	})
	tp.do(func(d *Doc) {
		if !d.Document().Focused().HasState(dom.StateFocusVisible) {
			t.Error("autofocused button on a new page does not match :focus-visible")
		}
	})
}
