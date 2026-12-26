//go:build linux

package wayland

import (
	"errors"
	"sync"
	"time"

	"browser/platform/internal/ptypes"
)

// xdg-foreign-unstable-v2: exports our toplevel surface to a compositor
// handle so xdg-desktop-portal dialogs (FileChooser, ScreenCast) can be
// parented to the browser window ("wayland:<handle>").

var _ ptypes.PortalParenter = (*Window)(nil)

var (
	ifXdgExporterV2 = &iface{
		name: "zxdg_exporter_v2",
		requests: []msgSig{
			{name: "destroy", sig: ""},
			{name: "export_toplevel", sig: "no"},
		},
	}
	ifXdgExportedV2 = &iface{
		name:   "zxdg_exported_v2",
		events: []msgSig{{name: "handle", sig: "s"}},
		requests: []msgSig{
			{name: "destroy", sig: ""},
		},
	}
)

const (
	opXdgExporterDestroy        = 0
	opXdgExporterExportToplevel = 1
	opXdgExportedDestroy        = 0
)

const maxForeignHandleBytes = 256

var (
	errNoForeignProtocol = errors.New("wayland: compositor has no zxdg_exporter_v2")
	errBadForeignHandle  = errors.New("wayland: invalid xdg-foreign handle")
	foreignHandleTimeout = 2 * time.Second
)

type foreignPending struct {
	done   chan struct{}
	handle string
	err    error
}

type foreignState struct {
	mu       sync.Mutex
	exported *object
	handle   string
	pending  *foreignPending
}

// validForeignHandle bounds and validates an untrusted handle string
// from the compositor before it is sent over D-Bus to xdg-desktop-portal.
func validForeignHandle(s string) bool {
	if len(s) == 0 || len(s) > maxForeignHandleBytes {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x21 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

// ExportHandle exports the window's toplevel via zxdg_exporter_v2 and
// returns the compositor handle (cached for the lifetime of the window).
// It returns errNoForeignProtocol when the compositor does not advertise
// zxdg_exporter_v2.
func (w *Window) ExportHandle() (string, error) {
	w.mu.Lock()
	closed := w.closed
	w.mu.Unlock()
	if closed {
		return "", ErrClosed
	}
	if w.exporter == nil || w.surface == nil {
		return "", errNoForeignProtocol
	}

	w.foreign.mu.Lock()
	if w.foreign.handle != "" {
		h := w.foreign.handle
		w.foreign.mu.Unlock()
		return h, nil
	}
	p := w.foreign.pending
	var exp *object
	if p == nil {
		p = &foreignPending{done: make(chan struct{})}
		w.foreign.pending = p
		var once sync.Once
		finish := func(h string, err error) {
			once.Do(func() {
				w.foreign.mu.Lock()
				if err == nil {
					w.foreign.handle = h
				}
				p.handle, p.err = h, err
				if w.foreign.pending == p {
					w.foreign.pending = nil
				}
				w.foreign.mu.Unlock()
				close(p.done)
			})
		}
		var err error
		exp, err = w.c.create(w.exporter, opXdgExporterExportToplevel, ifXdgExportedV2, 1,
			func(*object) handler {
				return func(op uint16, args []arg) {
					if op != 0 {
						return
					}
					h := args[0].s
					if !validForeignHandle(h) {
						finish("", errBadForeignHandle)
						return
					}
					finish(h, nil)
				}
			},
			func(m *msg, o *object) { m.u32(o.id).u32(w.surface.id) },
			w.surface)
		if err != nil {
			w.foreign.pending = nil
			w.foreign.mu.Unlock()
			return "", err
		}
		w.foreign.exported = exp
	}
	w.foreign.mu.Unlock()

	t := time.NewTimer(foreignHandleTimeout)
	defer t.Stop()
	select {
	case <-p.done:
		if p.err != nil {
			w.clearExported(exp)
			return "", p.err
		}
		return p.handle, nil
	case <-w.closing:
		return "", ErrClosed
	case <-w.c.done:
		return "", w.c.closeError()
	case <-t.C:
		w.clearExported(exp)
		return "", errors.New("wayland: timed out waiting for xdg-foreign handle")
	}
}

func (w *Window) clearExported(exp *object) {
	if exp == nil {
		return
	}
	w.foreign.mu.Lock()
	if w.foreign.exported == exp && w.foreign.handle == "" {
		w.foreign.exported = nil
		if w.foreign.pending != nil {
			w.foreign.pending = nil
		}
		w.foreign.mu.Unlock()
		w.c.destroy(exp, opXdgExportedDestroy)
		return
	}
	w.foreign.mu.Unlock()
}

// PortalParent implements ptypes.PortalParenter ("wayland:<handle>", or
// "" when xdg-foreign is unavailable).
func (w *Window) PortalParent() string {
	h, err := w.ExportHandle()
	if err != nil || h == "" {
		return ""
	}
	return "wayland:" + h
}

// destroyForeign destroys any exported handle and the exporter global
// (must run before wl_surface.destroy).
func (w *Window) destroyForeign() {
	w.foreign.mu.Lock()
	exp := w.foreign.exported
	w.foreign.exported = nil
	w.foreign.handle = ""
	w.foreign.pending = nil
	w.foreign.mu.Unlock()
	if exp != nil {
		w.c.destroy(exp, opXdgExportedDestroy)
	}
	if w.exporter != nil {
		w.c.destroy(w.exporter, opXdgExporterDestroy)
	}
}
