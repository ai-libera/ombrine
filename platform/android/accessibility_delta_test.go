//go:build linux || ios

package android

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"browser/a11y"
	"browser/internal/geom"
	"browser/platform/internal/ptypes"
)

func TestAccessibilityOptIn(t *testing.T) {
	w := new(Window)
	bridge, ok := any(w).(interface {
		SetAccessibility(*a11y.Hub, string) (func(), error)
	})
	if !ok {
		t.Fatal("no native accessibility bridge")
	}
	h := a11y.NewHub()
	stop, err := bridge.SetAccessibility(h, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	if h.Active() {
		t.Fatal("activated without a listener")
	}
}

type axCapture struct{ got a11y.Action }

func (h *axCapture) Do(a a11y.Action) bool { h.got = a; return true }

func axFixture() (*a11y.Hub, *a11y.Mirror, a11y.Node) {
	h := a11y.NewHub()
	root, page := h.NewTree(), h.NewTree()
	h.SetRoot(root)
	root.Apply(&a11y.Update{Root: 1, Focus: 1, ViewW: 300, ViewH: 400, Nodes: []a11y.Node{{ID: 1, Role: a11y.RoleWebView, ChildTree: page.ID()}}})
	page.SetOrigin(0, 40, geom.RectXYWH(0, 40, 300, 360))
	field := a11y.Node{ID: 2, Role: a11y.RoleTextField, Bounds: geom.RectXYWH(10, 25, 100, 20), Name: "City", Value: "a😀b", SelStart: 1, SelEnd: 2, Actions: a11y.ActDefault | a11y.ActFocus | a11y.ActSetValue | a11y.ActScrollIntoView}
	password := field
	password.ID, password.Value, password.Description, password.States = 3, "secret", "secret", a11y.StateProtected
	off := field
	off.ID, off.Name, off.Bounds = 4, "offscreen", geom.RectXYWH(10, 300, 10, 10)
	page.Apply(&a11y.Update{Root: 1, Focus: 2, Scale: 2, ScrollY: 10, Nodes: []a11y.Node{
		{ID: 1, Role: a11y.RoleRootWebArea, Children: []a11y.NodeID{2, 3, 4, 1}}, field, password, off}})
	return h, page, field
}

func TestAccessibilityDelta(t *testing.T) {
	h, page, field := axFixture()
	first := axBuild(h, axDelta{})
	p := first.delta(axDelta{}, 7, []axNotice{{ref: a11y.NodeRef{Tree: page.ID(), Node: 3}, text: "secret", epoch: page.Doc().Epoch}})
	if len(first.order) != 4 || bytes.Contains(p, []byte("secret")) || bytes.Contains(p, []byte("offscreen")) || !bytes.Contains(p, []byte(field.Value)) {
		t.Fatal("unexpected visibility or password leak")
	}
	if first.nodes[first.focus].rect != geom.RectXYWH(20, 70, 200, 40) {
		t.Fatal("wrong transform")
	}
	if first.changed(h) || axBuild(h, first).delta(first, 7, nil) != nil {
		t.Fatal("unchanged snapshot sent")
	}
	field.Name = "Town"
	page.Apply(&a11y.Update{Focus: 2, ScrollY: 10, Nodes: []a11y.Node{field}})
	if !first.changed(h) {
		t.Fatal("missed generation")
	}
	next := axBuild(h, first)
	delta := next.delta(first, 7, nil)
	if next.focus != first.focus || len(delta) >= len(p) || !bytes.Contains(delta, []byte("Town")) || bytes.Contains(delta, []byte("RootWebArea")) {
		t.Fatal("expected one record")
	}
	t.Logf("full %d bytes, single change %d, unchanged 0", len(p), len(delta))
	page.Apply(&a11y.Update{ScrollY: 290})
	scrolled := axBuild(h, next)
	if len(scrolled.order) != 3 || !bytes.Contains(scrolled.delta(next, 7, nil), []byte("offscreen")) {
		t.Fatal("scroll window")
	}
}

func TestAccessibilityActions(t *testing.T) {
	h, page, field := axFixture()
	h.Root().SetHandler(new(axCapture), nil)
	handler := new(axCapture)
	page.SetHandler(handler, nil)
	s := axBuild(h, axDelta{})
	w := &Window{events: make(chan ptypes.Event, 1)}
	send := func(id, op, start, end int, text string) bool {
		return w.axAction(h, s, newDec(new(enc).i32(id).i32(op).i32(start).i32(end).str(text).b))
	}
	for _, op := range []a11y.ActionKind{a11y.DoDefault, a11y.DoFocus, a11y.DoSetValue, a11y.DoSetSelection, a11y.DoShowContextMenu, a11y.DoScrollIntoView} {
		if !send(s.focus, int(op), 1, 3, "x") || handler.got.Kind != op || handler.got.Node != field.ID {
			t.Fatalf("action %d: %+v", op, handler.got)
		}
		if op == a11y.DoSetSelection && handler.got.End != 3 || op == a11y.DoSetValue && handler.got.Str != "x" {
			t.Fatal("action data")
		}
	}
	if send(s.focus, 5, 0, 4, "") || send(s.focus, 9, 0, 0, "") || send(0, 1, 0, 0, "") || send(s.focus, 257, 0, 0, "") || send(s.focus, 4, 0, 0, strings.Repeat("x", 8193)) {
		t.Fatal("invalid action accepted")
	}
	if !send(s.order[1], axBackward, 0, 0, "") || len(w.events) != 1 || (<-w.events).(ptypes.WheelEvent).DY >= 0 {
		t.Fatal("backward scroll")
	}
	h.Root().Apply(&a11y.Update{ViewW: 300, ViewH: 400, Nodes: []a11y.Node{{ID: 1, Role: a11y.RoleWebView}}})
	if send(s.focus, 1, 0, 0, "") || len(axBuild(h, s).order) != 1 {
		t.Fatal("detached page still accessible")
	}
}

func TestAccessibilityLimits(t *testing.T) {
	h, page, n := axFixture()
	root := a11y.Node{ID: 1, Role: a11y.RoleRootWebArea}
	var nodes []a11y.Node
	for i := range 1500 {
		n.ID = a11y.NodeID(i + 2)
		root.Children = append(root.Children, n.ID)
		nodes = append(nodes, n)
	}
	for _, value := range []string{"x", strings.Repeat("😀", 3000)} {
		for i := range nodes {
			nodes[i].Value = value
		}
		page.Apply(&a11y.Update{Nodes: append(nodes, root)})
		s := axBuild(h, axDelta{})
		p := s.delta(axDelta{}, 9, nil)
		if len(s.order) > axNodes || len(p) > MaxPayload || !bytes.Contains(p, []byte("City")) {
			t.Fatal("snapshot bounds")
		}
		t.Logf("%d visible fields, value %d bytes: %d nodes, %d bytes", len(nodes), len(value), len(s.order), len(p))
	}
}

func TestAccessibilityTransport(t *testing.T) {
	fd, sh := newSocketpairShell(t)
	c, err := dialFD(fd)
	if err != nil {
		t.Fatal(err)
	}
	defer c.shutdown()
	w := &Window{c: c}
	h, page, field := axFixture()
	header := func(id int) []byte { return new(enc).i32(axDeltaVersion).i32(id).b }
	w.handle(msg{typ: sAccessibility, p: header(8)})
	stop, err := w.SetAccessibility(h, "")
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	d := newDec(sh.recv(gAccessibility).p)
	if d.u32() != axDeltaVersion || d.u32() != 8 || !h.Active() {
		t.Fatal("initial update")
	}
	page.Apply(&a11y.Update{Events: []a11y.Event{{Node: field.ID, Kind: a11y.EventLiveRegionChanged, Text: "Saved"}}})
	w.handle(msg{typ: sAXAck, p: header(8)})
	if !bytes.Contains(sh.recv(gAccessibility).p, []byte("Saved")) {
		t.Fatal("live notice")
	}
	w.handle(msg{typ: sAccessibility, p: header(0)})
	for i := 0; i < 100 && h.Active(); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if h.Active() {
		t.Fatal("still active")
	}
}

func TestAccessibilityNewDocument(t *testing.T) {
	h, page, field := axFixture()
	handler := new(axCapture)
	page.SetHandler(handler, nil)
	old := axBuild(h, axDelta{})
	page.Apply(&a11y.Update{Root: 1, Focus: 2, Reset: true, Nodes: []a11y.Node{{ID: 1, Role: a11y.RoleRootWebArea, Children: []a11y.NodeID{2}}, field}})
	next := axBuild(h, old)
	if next.focus == 0 || next.focus == old.focus {
		t.Fatal("virtual ID reused on navigation")
	}
	click := new(enc).i32(old.focus).i32(1).i32(0).i32(0).str("")
	if new(Window).axAction(h, old, newDec(click.b)) {
		t.Fatal("stale click")
	}
}

func TestAccessibilityViewportScroll(t *testing.T) {
	for _, role := range []a11y.Role{a11y.RoleRootWebArea, a11y.RoleTabList} {
		h := a11y.NewHub()
		m := h.NewTree()
		h.SetRoot(m)
		m.Apply(&a11y.Update{Root: 1, ViewW: 1080, ViewH: 2200, Nodes: []a11y.Node{{ID: 1, Role: role}}})
		s := axBuild(h, axDelta{})
		w := &Window{events: make(chan ptypes.Event, 1)}
		for op, want := range map[int]float64{axForward: .8, axBackward: -.8} {
			d := new(enc).i32(s.order[0]).i32(op).i32(0).i32(0).str("")
			if !w.axAction(h, s, newDec(d.b)) || len(w.events) != 1 {
				t.Fatalf("%v: no wheel event", role)
			}
			e := (<-w.events).(ptypes.WheelEvent)
			if e.DeltaMode != ptypes.DeltaPage || e.DY != want {
				t.Errorf("%v: got %+v, want %g pages", role, e, want)
			}
		}
	}
}

func TestAccessibilityKeyboard(t *testing.T) {
	for _, role := range []a11y.Role{a11y.RoleTextField, a11y.RoleButton} {
		h := a11y.NewHub()
		m := h.NewTree()
		h.SetRoot(m)
		m.SetHandler(new(axCapture), nil)
		m.Apply(&a11y.Update{Root: 1, ViewW: 1080, ViewH: 2200, Nodes: []a11y.Node{{ID: 1, Role: role, Actions: a11y.ActDefault | a11y.ActFocus}}})
		s := axBuild(h, axDelta{})
		w := new(Window)
		for _, op := range []a11y.ActionKind{a11y.DoFocus, a11y.DoDefault, a11y.DoDefault} {
			w.lastTap = time.Time{} // the previous gesture expired
			d := new(enc).i32(s.order[0]).i32(int(op)).i32(0).i32(0).str("")
			if !w.axAction(h, s, newDec(d.b)) {
				t.Fatal("action rejected")
			}
			show, _ := w.editorLocked(ptypes.TextInputState{Kind: ptypes.TextInputURL})
			if show != (op == a11y.DoDefault) {
				t.Errorf("%v action %v: show=%v", role, op, show)
			}
		}
	}
}

func TestAccessibilityNoticeRetry(t *testing.T) {
	h, _, _ := axFixture()
	root := h.Root()
	first := axBuild(h, axDelta{})
	notices := make(chan axNotice, 2)
	notices <- axNotice{text: "Saved"}
	root.Apply(&a11y.Update{ViewW: 300, ViewH: 350})
	if _, ok := first.takeNotices(root, notices, 1); ok || len(notices) != 1 {
		t.Fatal("stale snapshot consumed a notice")
	}
	next := axBuild(h, first)
	notices <- axNotice{text: "Later"}
	if got, ok := next.takeNotices(root, notices, 1); !ok || len(got) != 1 || got[0].text != "Saved" || len(notices) != 1 {
		t.Fatal("retry lost or reordered notices")
	}
}
