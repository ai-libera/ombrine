package ui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sync/atomic"
	"testing"
	"weak"

	"browser/a11y"
	"browser/engine"
)

// axHasHeading reports whether the tree has a heading named name.
func axHasHeading(v a11y.View, name string) bool {
	var walk func(id a11y.NodeID, depth int) bool
	walk = func(id a11y.NodeID, depth int) bool {
		n := v.Node(id)
		if n == nil || depth > 64 {
			return false
		}
		if n.Role == a11y.RoleHeading && n.Name == name {
			return true
		}
		for _, c := range n.Children {
			if walk(c, depth+1) {
				return true
			}
		}
		return false
	}
	return walk(v.Doc().Root, 0)
}

// With assistive technology active, a discarded tab must give back its
// page (the tab's tree outlives it), and the restored page must get the
// tab's tree (issue #21).
func TestAXDiscardRestore(t *testing.T) {
	var loads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `<!doctype html><title>Fixture</title><h1>Load %d</h1>`, loads.Add(1))
	}))
	t.Cleanup(srv.Close) // after the browser stops (cleanups run last in, first out)
	h := startTabs(t, Config{Home: srv.URL + "/"}, false)
	h.waitFor("loaded", func() bool { return tabTitle(h.b.cur()) == "Fixture" && !h.b.cur().loading })
	h.b.Hub().SetActive(true)
	var x *tab
	var m *a11y.Mirror
	h.on(func() { x = h.b.cur() })
	h.waitFor("tab tree", func() bool {
		m = h.b.acc.ax.trees[x]
		return m != nil
	})
	waitTree(t, m, "first load", func(v a11y.View) bool { return axHasHeading(v, "Load 1") })

	h.on(func() { h.b.newTab(srv.URL + "/") })
	h.waitFor("second tab", func() bool { return h.b.cur() != x && loads.Load() == 2 && !h.b.cur().loading })
	var old weak.Pointer[engine.Page]
	h.on(func() {
		old = weak.Make(x.page)
		h.b.discardTab(x)
	})
	h.waitFor("discard", func() bool { return !x.x.checking && x.x.disc != nil })
	waitUntil(t, "discarded page collected", func() bool {
		runtime.GC()
		return old.Value() == nil
	})
	var discTree *a11y.Mirror
	h.on(func() {
		discTree = h.b.acc.ax.trees[x]
		if discTree == nil || discTree == m || discTree.Len() != 0 {
			t.Errorf("discarded tab's tree: %v (was %v), want a new empty tree", discTree, m)
		}
		if h.b.Hub().Tree(m.ID()) != nil {
			t.Error("the old page's tree is still registered")
		}
	})

	h.on(func() { h.b.switchTab(h.b.tabIndex(x)) })
	h.waitFor("restored", func() bool { return x.x.disc == nil && !x.loading })
	// the restored page gets a tree of its own (the old page may still
	// write to the old one while it shuts down)
	var restored *a11y.Mirror
	h.waitFor("restored page bound", func() bool {
		restored = h.b.acc.ax.trees[x]
		return restored != nil && restored != discTree && h.b.acc.ax.bound[x] == x.page
	})
	waitTree(t, restored, "restored page in the tab's tree", func(v a11y.View) bool { return axHasHeading(v, "Load 3") })
}
