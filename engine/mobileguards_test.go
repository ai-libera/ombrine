package engine

import (
	"testing"

	"browser/dom"
)

func TestMobileTouchStep(t *testing.T) {
	t.Parallel()
	p := &Page{}
	cp := &p.comp
	cp.p = p
	cp.started = true // inspect pending movement before composition
	cp.c = &compCommit{dpr: 2, maxY: 1000, hi: 1000}
	if !cp.touchScroll(0, 0, 0, 200) || cp.anim.on || cp.pend != 100 {
		t.Errorf("large touch animated=%v pending=%v", cp.anim.on, cp.pend)
	}
	if sameDevY(0, 10, 0) {
		t.Error("zero DPR hid movement")
	}
}

func TestMobileContentsTouchAction(t *testing.T) {
	t.Parallel()
	tp := newCompPage(t, stripesPage("", `<div style="display:contents;touch-action:none"><div>blocked</div></div>`), &frameLog{}, func(c *Config) { c.MaxTouchPoints = 5 })
	if tp.TouchPanImmediate() {
		t.Error("missed touch-action on boxless ancestor")
	}
}

func TestMobileTouchListenerInvalidates(t *testing.T) {
	t.Parallel()
	for _, typ := range []string{"touchstart", "touchmove"} {
		p := &Page{}
		p.comp.c = &compCommit{fastTouchPan: true, tgen: dom.TouchListenerGen()}
		if !p.TouchPanImmediate() {
			t.Fatal("clean commit delayed")
		}
		var listeners dom.ListenerList
		listeners.Add(&dom.Listener{Type: typ, Callback: 1})
		if p.TouchPanImmediate() {
			t.Errorf("%s registration left stale consent", typ)
		}
	}
}
