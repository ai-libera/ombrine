//go:build linux

package wayland

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"browser/platform/internal/ptypes"
)

func TestWaylandPortalParenterImplemented(t *testing.T) {
	g := append(defaultGlobals(), fakeGlobal{25, "zxdg_exporter_v2", 1})
	s := newFakeServer(t, g)
	var mu sync.Mutex
	exports := 0
	var destroyOrder []string
	s.setOnRequest(func(r fakeReq) bool {
		switch r.iface + "." + r.name {
		case "zxdg_exporter_v2.export_toplevel":
			mu.Lock()
			exports++
			mu.Unlock()
			s.send(newMsg(r.args[0].u, 0).str("xdg-handle-abc123"))
		case "zxdg_exported_v2.destroy", "wl_surface.destroy":
			mu.Lock()
			destroyOrder = append(destroyOrder, r.iface+"."+r.name)
			mu.Unlock()
		}
		return false
	})
	win := openFake(t, s, 64, 48)
	var pp ptypes.PortalParenter = win
	if got := pp.PortalParent(); got != "wayland:xdg-handle-abc123" {
		t.Fatalf("PortalParent() = %q, want wayland:xdg-handle-abc123", got)
	}
	// Second call must reuse the cached handle without exporting again.
	if got, err := win.ExportHandle(); err != nil || got != "xdg-handle-abc123" {
		t.Fatalf("second ExportHandle() = %q, %v", got, err)
	}
	mu.Lock()
	gotExports := exports
	mu.Unlock()
	if gotExports != 1 {
		t.Fatalf("export_toplevel called %d times, want 1", gotExports)
	}
	if err := win.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	mu.Lock()
	order := append([]string(nil), destroyOrder...)
	mu.Unlock()
	expIdx, surfIdx := -1, -1
	for i, n := range order {
		if n == "zxdg_exported_v2.destroy" && expIdx < 0 {
			expIdx = i
		}
		if n == "wl_surface.destroy" && surfIdx < 0 {
			surfIdx = i
		}
	}
	if expIdx < 0 || surfIdx < 0 || expIdx > surfIdx {
		t.Fatalf("expected zxdg_exported_v2.destroy before wl_surface.destroy, got %v", order)
	}
}

func TestWaylandForeignMissingGlobal(t *testing.T) {
	s := newFakeServer(t, defaultGlobals())
	win := openFake(t, s, 64, 48)
	if h, err := win.ExportHandle(); !errors.Is(err, errNoForeignProtocol) || h != "" {
		t.Fatalf("ExportHandle without global = %q, %v", h, err)
	}
	if got := win.PortalParent(); got != "" {
		t.Fatalf("PortalParent without global = %q, want empty", got)
	}
}

func TestWaylandForeignHostileHandleAndTimeout(t *testing.T) {
	for _, bad := range []string{"", "bad handle", "bad\nhandle", strings.Repeat("a", maxForeignHandleBytes+1)} {
		g := append(defaultGlobals(), fakeGlobal{25, "zxdg_exporter_v2", 1})
		s := newFakeServer(t, g)
		s.setOnRequest(func(r fakeReq) bool {
			if r.iface+"."+r.name == "zxdg_exporter_v2.export_toplevel" {
				s.send(newMsg(r.args[0].u, 0).str(bad))
			}
			return false
		})
		win := openFake(t, s, 64, 48)
		if h, err := win.ExportHandle(); !errors.Is(err, errBadForeignHandle) || h != "" {
			t.Errorf("bad handle %q: got %q, %v", bad, h, err)
		}
		if got := win.PortalParent(); got != "" {
			t.Errorf("PortalParent on bad handle %q: got %q", bad, got)
		}
	}

	// Timeout when compositor never emits handle.
	old := foreignHandleTimeout
	foreignHandleTimeout = 60 * time.Millisecond
	defer func() { foreignHandleTimeout = old }()
	g := append(defaultGlobals(), fakeGlobal{25, "zxdg_exporter_v2", 1})
	s := newFakeServer(t, g)
	win := openFake(t, s, 64, 48)
	if h, err := win.ExportHandle(); err == nil || h != "" {
		t.Fatalf("expected timeout error, got %q, %v", h, err)
	}
}
