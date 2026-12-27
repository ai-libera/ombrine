//go:build linux || ios

package android

import (
	"testing"
	"time"

	"browser/a11y"
	"browser/platform/internal/ptypes"
)

func TestTalkBackPageFocus(t *testing.T) {
	h, page, _ := axFixture()
	root := h.Root()
	root.Apply(&a11y.Update{Focus: 5, ViewW: 300, ViewH: 400, Nodes: []a11y.Node{{ID: 5, Role: a11y.RoleTextField}}})
	s := axBuild(h, axDelta{})
	id := s.ids[a11y.NodeRef{Tree: page.ID(), Node: 3}]
	w := new(Window)
	click := func() bool { return w.axAction(h, s, newDec(new(enc).i32(id).i32(1).i32(0).i32(0).str("").b)) }
	field := new(axCapture)
	page.SetHandler(field, nil)
	if click() || field.got.Node != 0 {
		t.Error("dispatched password click despite refused host focus")
	}
	host := new(axCapture)
	root.SetHandler(host, nil)
	if !click() || host.got.Node != 1 || host.got.Kind != a11y.DoFocus || field.got.Node != 3 {
		t.Errorf("password activation: host=%+v field=%+v", host.got, field.got)
	}
}

func TestTalkBackRepeatEditor(t *testing.T) {
	fd, sh := newSocketpairShell(t)
	c, err := dialFD(fd)
	if err != nil {
		t.Fatal(err)
	}
	defer c.shutdown()
	w := &Window{c: c}
	h, page, field := axFixture()
	h.Root().SetHandler(new(axCapture), nil)
	page.SetHandler(new(axCapture), nil)
	field.States |= a11y.StateFocused
	page.Apply(&a11y.Update{Focus: 2, ScrollY: 10, Nodes: []a11y.Node{field}})
	s := axBuild(h, axDelta{})
	// Autofocus can precede caret geometry. Back leaves the editor active.
	w.editorLocked(ptypes.TextInputState{Kind: ptypes.TextInputText})
	for range 2 {
		w.mu.Lock()
		w.lastTap = time.Now().Add(-time.Second)
		w.mu.Unlock()
		if !w.axAction(h, s, newDec(new(enc).i32(s.focus).i32(1).i32(0).i32(0).str("").b)) {
			t.Fatal("click refused")
		}
		d := newDec(sh.recv(gTextInput).p)
		kind, _, flags := d.u32(), d.u32(), d.u32()
		if kind != uint32(ptypes.TextInputText) || flags&1 == 0 {
			t.Fatal("keyboard not shown")
		}
	}
}
