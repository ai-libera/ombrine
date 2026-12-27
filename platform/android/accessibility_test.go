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

func TestShellAccessibilityProvider(t *testing.T) {
	var win any = new(Window)
	if _, ok := win.(interface {
		SetAccessibility(*a11y.Hub, string) (func(), error)
	}); !ok {
		t.Fatal("missing native accessibility provider")
	}
}

func TestAXWindow(t *testing.T) {
	h := a11y.NewHub()
	root, page := h.NewTree(), h.NewTree()
	h.SetRoot(root)
	root.Apply(&a11y.Update{Root: 1, Nodes: []a11y.Node{
		{ID: 1, Children: []a11y.NodeID{2, 3}},
		{ID: 2, Role: a11y.RoleButton, Name: "Back", Bounds: geom.RectXYWH(0, 0, 20, 20)},
		{ID: 3, Role: a11y.RoleWebView, ChildTree: page.ID()},
	}})
	page.SetOrigin(0, 20, geom.RectXYWH(0, 20, 200, 100))
	box := geom.RectXYWH(5, 5, 50, 20)
	page.Apply(&a11y.Update{Root: 1, Scale: 2, ScrollY: 10, Nodes: []a11y.Node{
		{ID: 1, Role: a11y.RoleRootWebArea, Actions: a11y.ActFocus, Bounds: box, Children: []a11y.NodeID{2, 3, 4}},
		{ID: 2, Role: a11y.RoleTextField, States: a11y.StateProtected, Name: "Passcode", Value: "secret", Description: "secret", Bounds: box, Children: []a11y.NodeID{5}},
		{ID: 3, Role: a11y.RoleLink, Name: "Outside", Bounds: geom.RectXYWH(0, 80, 10, 10)},
		{ID: 4, Role: a11y.RoleButton, Name: "Save", Bounds: box, Children: []a11y.NodeID{6}},
		{ID: 5, Role: a11y.RoleStaticText, Name: "secret", Bounds: box},
		{ID: 6, Role: a11y.RoleStaticText, Name: "Save", Bounds: box},
	}})
	s := snapshotAX(h, root, geom.RectXYWH(0, 0, 200, 120))
	if s.page != page.ID() || len(s.visible) != 3 || bytes.Contains(s.data.b, []byte("secret")) || bytes.Contains(s.data.b, []byte("Outside")) {
		t.Fatalf("bad snapshot: %v", s.visible)
	}
	d := newDec(s.data.b)
	for i, label := range []string{"Back", "Passcode", "Save"} {
		d.u32()
		d.u64()
		flags := d.u32()
		rect := [4]int{d.i32(), d.i32(), d.i32(), d.i32()}
		if i > 0 && rect != [4]int{10, 20, 110, 50} {
			t.Errorf("rect = %v", rect)
		}
		if i == 1 && flags&axSecure == 0 {
			t.Error("missing secure flag")
		}
		d.str(64)
		if got := d.str(1024); got != label {
			t.Errorf("label = %q", got)
		}
		d.str(1024)
		d.str(512)
	}
	if !d.ok || len(d.b) != 0 {
		t.Fatal("bad record encoding")
	}
}

func TestAXLimits(t *testing.T) {
	h := a11y.NewHub()
	m := h.NewTree()
	box := geom.RectXYWH(0, 0, 10, 10)
	for _, label := range []string{"x", strings.Repeat("界", 5000)} {
		nodes := []a11y.Node{{ID: 1}}
		for id := a11y.NodeID(2); id <= 800; id++ {
			nodes[0].Children = append(nodes[0].Children, id)
			nodes = append(nodes, a11y.Node{ID: id, Role: a11y.RoleButton, Name: label, Bounds: box})
		}
		m.Apply(&a11y.Update{Root: 1, Nodes: nodes})
		s := snapshotAX(h, m, box)
		if len(s.visible) > 512 || len(s.visible) == 0 || len(s.data.b) > MaxPayload-2048 || label == "x" && len(s.visible) != 512 {
			t.Fatalf("count=%d size=%d", len(s.visible), len(s.data.b))
		}
	}
}

type axHandler chan a11y.Action

func (ch axHandler) Do(a a11y.Action) bool { ch <- a; return true }

func TestAXSubscriptionAndAction(t *testing.T) {
	fd, sh := newSocketpairShell(t)
	c, err := dialFD(fd)
	if err != nil {
		t.Fatal(err)
	}
	defer c.c.Close()
	w := &Window{c: c, events: make(chan ptypes.Event, 1)}
	w.cfg.w, w.cfg.h = 200, 300
	w.cfg.dpi = 480
	h := a11y.NewHub()
	root, page := h.NewTree(), h.NewTree()
	h.SetRoot(root)
	root.Apply(&a11y.Update{Root: 1, Nodes: []a11y.Node{{ID: 1, Role: a11y.RoleWebView, ChildTree: page.ID()}}})
	box := geom.RectXYWH(0, 0, 200, 300)
	page.SetOrigin(0, 0, box)
	page.Apply(&a11y.Update{Root: 2, Nodes: []a11y.Node{{ID: 2, Role: a11y.RoleSlider, Name: "Level", Actions: a11y.ActIncrement, Bounds: box}}})
	root.SetHandler(make(axHandler, 2), nil)
	ch := make(axHandler, 2)
	page.SetHandler(ch, nil)
	w.handle(msg{typ: 23, p: new(enc).u32(3).u32(1).b})
	if w.ax.session != 0 {
		t.Fatal("accepted unsupported version")
	}
	w.handle(msg{typ: 23, p: new(enc).u32(1).u32(1).b})
	stop, err := w.SetAccessibility(h, "")
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	d := newDec(sh.recv(119).p)
	if !h.Active() || d.u32() != 1 || d.u32() != 1 || d.str(1024) != "" || d.u32() != 1 {
		t.Fatal("missing initial screen")
	}
	page.Apply(&a11y.Update{Events: []a11y.Event{{Kind: a11y.EventLiveRegionChanged, Node: 2, Text: "Saved"}}})
	d = newDec(sh.recv(119).p)
	if d.u32() != 1 || d.u32() != 0 || d.str(1024) != "Saved" {
		t.Fatal("missing announcement")
	}
	action := func(op uint32) { w.handle(msg{typ: 24, p: new(enc).u32(1).u32(uint32(page.ID())).u64(2).u32(op).b}) }
	action(1)
	action(3)
	select {
	case a := <-ch:
		if a.Kind != a11y.DoDecrement || a.Node != 2 {
			t.Fatalf("wrong action %v", a)
		}
	case <-time.After(time.Second):
		t.Fatal("action timeout")
	}
	action(5)
	select {
	case e := <-w.events:
		if wheel := e.(ptypes.WheelEvent); wheel.DeltaMode != ptypes.DeltaPage || wheel.DY != 0.7 {
			t.Error("wrong scroll direction")
		}
	case <-time.After(time.Second):
		t.Fatal("scroll timeout")
	}
	w.handle(msg{typ: 23, p: new(enc).u32(1).u32(0).b})
	for i := 0; i < 100 && h.Active(); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if h.Active() {
		t.Error("still active")
	}
}

func TestAXPasswordFromAddress(t *testing.T) {
	h := a11y.NewHub()
	root, page := h.NewTree(), h.NewTree()
	h.SetRoot(root)
	root.Apply(&a11y.Update{Root: 1, Focus: 2, Nodes: []a11y.Node{
		{ID: 1, Children: []a11y.NodeID{2, 3}},
		{ID: 2, Role: a11y.RoleTextField, States: a11y.StateFocused},
		{ID: 3, Role: a11y.RoleWebView, ChildTree: page.ID()},
	}})
	page.Apply(&a11y.Update{Root: 4, Focus: 4, Nodes: []a11y.Node{
		{ID: 4, Role: a11y.RoleTextField, States: a11y.StateFocused | a11y.StateProtected, Actions: a11y.ActDefault | a11y.ActFocus},
	}})
	ch := make(axHandler, 3)
	root.SetHandler(ch, nil)
	page.SetHandler(ch, nil)
	w := new(Window)
	w.performAX(h, axRequest{a11y.NodeRef{Tree: page.ID(), Node: 4}, 1})
	for _, id := range []a11y.NodeID{3, 4} {
		select {
		case a := <-ch:
			if a.Kind != a11y.DoFocus || a.Node != id {
				t.Fatalf("want focus %d, got %+v", id, a)
			}
		default:
			t.Fatalf("missing focus %d", id)
		}
	}
	if w.lastTap.IsZero() {
		t.Error("missing keyboard gesture")
	}
}

func TestAXProtectedNames(t *testing.T) {
	for _, from := range []a11y.NameFrom{a11y.NameFromValue, a11y.NameFromContents} {
		var s axSnapshot
		n := a11y.Node{Role: a11y.RoleTextField, InputType: "password", NameFrom: from, Name: "secret"}
		if !s.add(a11y.NodeRef{}, &n, geom.RectXYWH(0, 0, 10, 10)) || bytes.Contains(s.data.b, []byte("secret")) {
			t.Error("unsafe password record")
		}
	}
}

func TestAXSwitchAndLive(t *testing.T) {
	fd, sh := newSocketpairShell(t)
	c, err := dialFD(fd)
	if err != nil {
		t.Fatal(err)
	}
	defer c.c.Close()
	w := &Window{c: c, events: make(chan ptypes.Event, 1)}
	w.cfg.w, w.cfg.h = 200, 300
	h := a11y.NewHub()
	root, first, second := h.NewTree(), h.NewTree(), h.NewTree()
	h.SetRoot(root)
	box := geom.RectXYWH(0, 0, 200, 300)
	graft := func(page *a11y.Mirror) {
		root.Apply(&a11y.Update{Root: 1, Nodes: []a11y.Node{{ID: 1, Role: a11y.RoleWebView, ChildTree: page.ID()}}})
	}
	graft(first)
	first.Apply(&a11y.Update{})
	first.Apply(&a11y.Update{})
	stop, err := w.SetAccessibility(h, "")
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	time.Sleep(160 * time.Millisecond)
	if h.Active() {
		t.Fatal("activated before subscription")
	}
	w.handle(msg{typ: sAccessibility, p: new(enc).u32(1).u32(1).b})
	sh.recv(gAccessibility)
	w.handle(msg{typ: sAXAction, p: new(enc).u32(1).u32(0).u64(0).u32(4).b})
	select {
	case e := <-w.events:
		if e.(ptypes.WheelEvent).DY != -0.7 {
			t.Error("wrong surface scroll")
		}
	case <-time.After(time.Second):
		t.Error("empty window did not scroll")
	}
	second.SetOrigin(0, 0, box)
	graft(second)
	second.Apply(&a11y.Update{Root: 2, Nodes: []a11y.Node{{ID: 2, Role: a11y.RoleStatus, Name: "Loaded", Bounds: box}},
		Events: []a11y.Event{{Kind: a11y.EventLiveRegionChanged, Node: 2, Text: "Ready"}}})
	d := newDec(sh.recv(gAccessibility).p)
	if d.u32() != 1 || d.u32() != 1 || d.str(1024) != "Ready" {
		t.Error("lost new tab announcement")
	}
	second.Apply(&a11y.Update{Nodes: []a11y.Node{{ID: 2, Role: a11y.RoleTextField, InputType: "password", Name: "Pass", Bounds: box}}})
	if !bytes.Contains(sh.recv(gAccessibility).p, []byte("Pass")) {
		t.Error("missed silent generation change")
	}
	second.Apply(&a11y.Update{Events: []a11y.Event{{Kind: a11y.EventLiveRegionChanged, Node: 2, Text: "secret"}, {Kind: a11y.EventLoadComplete}}})
	if bytes.Contains(sh.recv(gAccessibility).p, []byte("secret")) {
		t.Error("protected live text")
	}
}
