package ui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestUIInspectResponsive(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<!doctype html><title>Preview</title><script>
    window.addEventListener('touchstart', () => window.tappedWidth = innerWidth)
  </script>`)
	}))
	defer srv.Close()
	h := startUI(t, srv.URL)
	h.waitTitle("Preview")
	var target *tab
	var dock *inspectDock
	var top int
	h.call(func() {
		target = h.b.cur()
		h.b.toggleInspector()
		dock = target.dock
		top = h.b.ch
	})
	if dock == nil {
		t.Fatal("missing dock")
	}
	h.clickInspectButton(dock, "responsive")
	h.clickInspectButton(dock, "phone")
	h.clickInspectButton(dock, "touch")
	waitUntil(t, "simulated touch", func() bool { _, _, touch := target.page.ResponsivePreview(); return touch })
	// A listener installed at load and an IDL handler installed in the
	// preview should receive the same simulated tap, in registration order.
	target.page.Eval(`window.ontouchstart=()=>document.title="Tapped "+window.tappedWidth; document.title="Touch ready"`)
	h.waitTitle("Touch ready")
	h.clickAt(25, top+30)
	h.waitTitle("Tapped 390")
	h.key("F12", "", 0)
	waitUntil(t, "restored", func() bool { w, _, _ := target.page.ResponsivePreview(); return w == 0 })
}
