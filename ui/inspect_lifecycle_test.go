package ui

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"browser/a11y"
	"browser/engine"
)

func startInspectDock(t *testing.T) (*uiHarness, *tab, *inspectDock) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<!doctype html><title>Dock target</title><p id="chosen">Target element</p>`)
	}))
	t.Cleanup(srv.Close)
	h := startUI(t, srv.URL)
	h.waitTitle("Dock target")
	var target *tab
	var dock *inspectDock
	h.call(func() { target = h.b.cur(); h.b.toggleInspector(); dock = target.dock })
	if dock == nil {
		t.Fatal("dock did not open")
	}
	return h, target, dock
}

func TestInspectDockSelectionKeepsPreview(t *testing.T) {
	h, target, dock := startInspectDock(t)
	h.clickInspectButton(dock, "responsive")
	h.clickInspectButton(dock, "phone")
	waitUntil(t, "phone viewport", func() bool { w, _, _ := target.page.ResponsivePreview(); return w > 0 })
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	var ref string
	gotRef := target.page.Do(ctx, func(d *engine.Doc) { ref = d.AgentRef(d.Document().GetElementByID("chosen")) })
	cancel()
	if !gotRef || ref == "" {
		t.Fatal("could not resolve element")
	}
	inspectorGen := dock.page.AgentGeneration()
	h.call(func() { h.b.showInspector(target, ref, true) })
	waitUntil(t, "element inspector", func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		var found bool
		return dock.page.Do(ctx, func(d *engine.Doc) {
			if body := d.Document().Body(); body != nil {
				found = strings.Contains(body.TextContent(), "p#chosen")
			}
		}) && found
	})
	if got := dock.page.AgentGeneration(); got != inspectorGen {
		t.Errorf("selecting an element reloaded the inspector, generation %d to %d", inspectorGen, got)
	}
	if w, _, _ := target.page.ResponsivePreview(); w == 0 {
		t.Error("selecting an element ended the responsive preview")
	}
}

func TestInspectDockKeptAtTabLimit(t *testing.T) {
	h, target, dock := startInspectDock(t)
	h.call(func() {
		b := h.b
		saved := b.tabs
		defer func() { b.tabs = saved }()
		b.tabs = append([]*tab{}, saved...)
		for len(b.tabs) < maxTabs {
			b.tabs = append(b.tabs, &tab{})
		}
		if b.canOpenInspectTab(target) {
			t.Error("Open in tab should be disabled at the tab limit")
		}
		b.openInspector(target, "")
		if target.dock != dock || b.cur() != target {
			t.Error("failed tab creation replaced the active dock")
		}
	})
}

func TestInspectDockMoveToTab(t *testing.T) {
	h, target, dock := startInspectDock(t)
	h.clickInspectButton(dock, "responsive")
	h.clickInspectButton(dock, "phone")
	waitUntil(t, "phone viewport", func() bool {
		w, _, _ := target.page.ResponsivePreview()
		return w > 0
	})
	h.clickInspectButton(dock, "debug")
	h.clickInspectButton(dock, "pause")
	contains := func(p *engine.Page, text string) bool {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		var ok bool
		return p.Do(ctx, func(d *engine.Doc) {
			if body := d.Document().Body(); body != nil {
				ok = strings.Contains(body.TextContent(), text)
			}
		}) && ok
	}
	waitUntil(t, "breakpoint armed", func() bool { return contains(dock.page, "Breakpoint on debugger;") })
	target.page.Eval("debugger; document.title = 'Resumed'")
	waitUntil(t, "paused in dock", func() bool { return contains(dock.page, "Hits 1") })
	var x, y int
	h.call(func() {
		r := h.b.inspectDockControls()[dockAXOpen-1]
		x, y = (r.Min.X+r.Max.X)/2, (r.Min.Y+r.Max.Y)/2
	})
	h.clickAt(x, y)
	var tab *tab
	waitUntil(t, "standalone inspector", func() bool {
		h.call(func() { tab = h.b.cur() })
		return tab != nil && tab != target && contains(tab.page, "Hits 1")
	})
	if w, _, _ := target.page.ResponsivePreview(); w == 0 {
		t.Error("opening the tab ended the phone preview")
	}
	h.call(func() { h.b.closeTab(h.b.tabIndex(tab)) })
	h.waitTitle("Resumed")
	waitUntil(t, "preview released", func() bool {
		w, _, _ := target.page.ResponsivePreview()
		return w == 0
	})
}

func TestInspectDockAccessibilityLifecycle(t *testing.T) {
	h, _, dock := startInspectDock(t)
	hub := h.b.Hub()
	root := hub.Root()
	hub.SetActive(true)
	var dockID a11y.NodeID
	var treeID a11y.TreeID
	waitTree(t, root, "focused dock", func(v a11y.View) bool {
		n := v.Node(v.Doc().Focus)
		if n == nil || n.Name != "Developer tools" || n.ChildTree == 0 {
			return false
		}
		dockID, treeID = n.ID, n.ChildTree
		return true
	})
	child := hub.Tree(treeID)
	if child == nil {
		t.Fatal("missing dock document tree")
	}
	waitTree(t, child, "inspector document", func(v a11y.View) bool { return strings.HasPrefix(v.Doc().Title, "Developer tools") })
	root.Read(func(v a11y.View) {
		if !v.Node(axWebView).Bounds.Intersect(v.Node(dockID).Bounds).Empty() {
			t.Error("dock accessibility bounds overlap the inspected page")
		}
		if n := v.Node(dockID + dockAXOpen); n == nil || n.Name != "Open in tab" || n.Actions&a11y.ActDefault == 0 {
			t.Errorf("missing open-in-tab action: %+v", n)
		}
	})
	splitter := dockID + dockAXSplitter
	root.Do(a11y.Action{Kind: a11y.DoFocus, Node: splitter})
	root.Do(a11y.Action{Kind: a11y.DoSetValue, Node: splitter, Number: 200})
	waitTree(t, root, "resized dock", func(v a11y.View) bool {
		n := v.Node(splitter)
		return n != nil && v.Doc().Focus == splitter && n.HasRange && n.ValueNow == 200
	})
	// Moving from a chrome control into the child document through the
	// accessibility tree should also move the keyboard into that document.
	var field a11y.NodeID
	waitTree(t, child, "enabled console input", func(v a11y.View) bool {
		pending := []a11y.NodeID{v.Doc().Root}
		for len(pending) > 0 {
			n := v.Node(pending[0])
			pending = pending[1:]
			if n == nil {
				continue
			}
			if n.Role == a11y.RoleTextField && n.Name == "JavaScript to run in the page" && n.States&a11y.StateDisabled == 0 {
				field = n.ID
				return true
			}
			pending = append(pending, n.Children...)
		}
		return false
	})
	if !child.Do(a11y.Action{Kind: a11y.DoFocus, Node: field}) {
		t.Fatal("console input rejected accessibility focus")
	}
	waitTree(t, root, "focus returned to dock document", func(v a11y.View) bool { return v.Doc().Focus == dockID })
	h.key("q", "q", 0)
	waitTree(t, child, "typing in console", func(v a11y.View) bool {
		n := v.Node(field)
		return n != nil && v.Doc().Focus == field && n.Value == "q"
	})
	root.Do(a11y.Action{Kind: a11y.DoDefault, Node: dockID + dockAXClose})
	waitTree(t, root, "closed dock", func(v a11y.View) bool { return v.Node(dockID) == nil && v.Doc().Focus == axWebView })
	if hub.Tree(treeID) != nil || child.Do(a11y.Action{Kind: a11y.DoFocus, Node: child.Doc().Focus}) {
		t.Fatal("closed dock still accepts accessibility actions")
	}
	h.call(func() {
		if h.b.cur().dock == dock {
			t.Error("accessibility close did not close the dock")
		}
	})
}
