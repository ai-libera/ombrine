//go:build linux || ios

package android

import (
	"bytes"
	"math"
	"strconv"
	"sync"
	"time"

	"browser/a11y"
	"browser/internal/geom"
	"browser/platform/internal/ptypes"
)

const (
	sAccessibility = 23
	sAXAction      = 24
	gAccessibility = 119
	axVersion      = 1
	axLimit        = 512
)

const (
	axControl uint32 = 1 << iota
	axSelected
	axDisabled
	axSecure
	axLive
	axAdjustable
	axEditable
	axActivate
)

type axBridge struct {
	mu      sync.Mutex
	enabled bool
	wake    chan struct{}
	actions chan axRequest
}

type axRequest struct {
	ref a11y.NodeRef
	op  uint32
}

func (b *axBridge) receive(m msg) {
	d := newDec(m.p)
	if d.u32() != axVersion {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if m.typ == sAccessibility {
		on := d.u32()
		if !d.ok || len(d.b) != 0 || on > 1 {
			return
		}
		b.enabled = on != 0
		select {
		case b.wake <- struct{}{}:
		default:
		}
		return
	}
	r := axRequest{a11y.NodeRef{Tree: a11y.TreeID(d.u32()), Node: a11y.NodeID(d.u64())}, d.u32()}
	if b.enabled && d.ok && len(d.b) == 0 {
		select {
		case b.actions <- r:
		default:
		}
	}
}

// SetAccessibility implements the native window provider. The shell can
// request accessibility before the UI has attached its Hub.
func (w *Window) SetAccessibility(h *a11y.Hub, _ string) (func(), error) {
	b := &w.ax
	b.mu.Lock()
	b.wake = make(chan struct{}, 1)
	b.actions = make(chan axRequest, 16)
	b.wake <- struct{}{}
	b.mu.Unlock()
	stop := make(chan struct{})
	go w.serveAX(h, stop)
	return func() { close(stop) }, nil
}

type axNotice struct {
	tree  a11y.TreeID
	event a11y.Event
}

func (w *Window) serveAX(h *a11y.Hub, stop <-chan struct{}) {
	b := &w.ax
	notices := make(chan axNotice, 16)
	var unsubscribe func()
	var ticker *time.Ticker
	var ticks <-chan time.Time
	var last axSnapshot
	var rootGen uint64
	var screen bool
	var live axNotice
	disable := func() {
		if ticker != nil {
			ticker.Stop()
			ticker = nil
			ticks = nil
			unsubscribe()
			h.SetActive(false)
			last = axSnapshot{}
			live = axNotice{}
		}
	}
	defer disable()
	for {
		select {
		case <-stop:
			return
		case <-w.c.done:
			return
		case <-b.wake:
			b.mu.Lock()
			on := b.enabled
			b.mu.Unlock()
			if !on {
				disable()
				continue
			}
			if ticker != nil {
				continue
			}
			unsubscribe = h.Subscribe(func(tree a11y.TreeID, events []a11y.Event) {
				for _, e := range events[:min(len(events), 256)] {
					switch e.Kind {
					case a11y.EventLiveRegionChanged, a11y.EventAlert, a11y.EventDocumentChanged, a11y.EventLoadComplete:
						select {
						case notices <- axNotice{tree, e}:
						default:
							return
						}
					}
				}
			})
			screen = true
			ticker = time.NewTicker(125 * time.Millisecond)
			ticks = ticker.C
			h.SetActive(true)
		case n := <-notices:
			if ticker == nil || !activeAXPage(h, n.tree) {
				continue
			}
			if n.event.Kind == a11y.EventDocumentChanged || n.event.Kind == a11y.EventLoadComplete {
				screen = true
			} else {
				live = n
			}
		case r := <-b.actions:
			if ticker != nil && (last.visible[r.ref] || r.ref == (a11y.NodeRef{}) && r.op >= 4 && r.op <= 7) {
				w.performAX(h, r)
			}
		case <-ticks:
			root := h.Root()
			if root == nil {
				continue
			}
			rg, pg := root.Generation(), uint64(0)
			if page := h.Tree(last.page); page != nil {
				pg = page.Generation()
			}
			// Geometry-only updates need not carry events.
			if !screen && live.tree == 0 && rg == rootGen && pg == last.pageGen {
				continue
			}
			rootGen = rg
			width, height := w.Size()
			next := snapshotAX(h, root, geom.RectXYWH(0, 0, float64(width), float64(height)))
			screen = screen || next.page != last.page
			announcement := ""
			if live.tree != 0 && live.tree == next.page {
				if page := h.Tree(next.page); page != nil {
					if n, ok := page.Node(live.event.Node); ok && !protectedAX(&n) {
						announcement = clipUTF8(live.event.Text, 1024)
						if announcement == "" {
							announcement = clipUTF8(n.Name, 1024)
						}
					}
				}
			}
			live = axNotice{}
			if screen || announcement != "" || !bytes.Equal(next.data.b, last.data.b) {
				payload := new(enc).u32(axVersion).bool(screen).str(announcement).u32(uint32(len(next.visible)))
				w.c.send(gAccessibility, append(payload.b, next.data.b...))
			}
			last = next
			screen = false
		}
	}
}

type axSnapshot struct {
	data    enc
	page    a11y.TreeID
	pageGen uint64
	visible map[a11y.NodeRef]bool
}

func protectedAX(n *a11y.Node) bool {
	return n.States.Has(a11y.StateProtected) || n.InputType == "password"
}

func snapshotAX(h *a11y.Hub, root *a11y.Mirror, window geom.Rect) axSnapshot {
	s := axSnapshot{visible: make(map[a11y.NodeRef]bool)}
	// Never acquire another mirror or the Hub while holding a read lock.
	scan := func(m *a11y.Mirror) {
		if len(s.visible) >= axLimit || len(s.data.b) >= 512<<10 {
			return
		}
		m.Read(func(v a11y.View) {
			clip := window
			if m != root {
				s.pageGen = v.Generation()
				clip = clip.Intersect(v.Clip())
			}
			budget := 220000
			var walk func(a11y.NodeID, int, bool)
			walk = func(id a11y.NodeID, depth int, suppressText bool) {
				budget--
				n := v.Node(id)
				if n == nil || depth > 512 || n.States.Has(a11y.StateInvisible) {
					return
				}
				if m == root && n.Role == a11y.RoleWebView {
					s.page = n.ChildTree
					return
				}
				ref := a11y.NodeRef{Tree: m.ID(), Node: id}
				r := v.ToWindow(n.Bounds).Intersect(clip)
				if r.W() > 0 && r.H() > 0 && !s.visible[ref] && !(suppressText && n.Role.IsText()) && s.add(ref, n, r) {
					s.visible[ref] = true
					suppressText = suppressText || n.Name != ""
				}
				if protectedAX(n) {
					return
				}
				for _, kid := range n.Children {
					if budget <= 0 || len(s.visible) >= axLimit || len(s.data.b) >= 512<<10 {
						break
					}
					walk(kid, depth+1, suppressText)
				}
			}
			walk(v.Doc().Root, 0, false)
		})
	}
	scan(root)
	if page := h.Tree(s.page); page != nil && page != root {
		scan(page)
	}
	return s
}

func (s *axSnapshot) add(ref a11y.NodeRef, n *a11y.Node, r geom.Rect) bool {
	// The document can take keyboard focus but is not a full-screen button.
	if n.Role == a11y.RoleRootWebArea {
		return false
	}
	var flags uint32
	if n.Role.IsControl() {
		flags |= axControl
	}
	if n.States&(a11y.StateSelected|a11y.StateChecked|a11y.StatePressed) != 0 {
		flags |= axSelected
	}
	if n.States.Has(a11y.StateDisabled) {
		flags |= axDisabled
	}
	if n.Live != "" && n.Live != "off" {
		flags |= axLive
	}
	if n.Actions&a11y.ActIncrement != 0 {
		flags |= axAdjustable
	}
	if n.Role.IsTextField() || n.States.Has(a11y.StateEditable) {
		flags |= axEditable
	}
	if n.Actions&(a11y.ActDefault|a11y.ActFocus) != 0 {
		flags |= axActivate
	}
	label, value, hint := n.Name, n.Value, n.Description
	if label == "" {
		label = n.Placeholder
	}
	if n.HasRange && value == "" {
		value = strconv.FormatFloat(n.ValueNow, 'g', -1, 64)
	}
	if protectedAX(n) {
		flags |= axSecure
		value, hint = "", ""
		if n.NameFrom == a11y.NameFromValue || n.NameFrom == a11y.NameFromContents {
			label = ""
		}
	}
	if flags&(axControl|axActivate|axEditable) == 0 {
		switch n.Role {
		case a11y.RoleStaticText, a11y.RoleImage, a11y.RoleHeading, a11y.RoleProgressBar, a11y.RoleStatus, a11y.RoleAlert:
			if label == "" && value == "" {
				return false
			}
		default:
			return false
		}
	}
	e := &s.data
	e.u32(uint32(ref.Tree)).u64(uint64(ref.Node)).u32(flags)
	e.i32(int(math.Floor(r.Min.X))).i32(int(math.Floor(r.Min.Y))).i32(int(math.Ceil(r.Max.X))).i32(int(math.Ceil(r.Max.Y)))
	e.str(n.Role.String()).str(clipUTF8(label, 1024)).str(clipUTF8(value, 1024)).str(clipUTF8(hint, 512))
	return true
}

func activeAXPage(h *a11y.Hub, id a11y.TreeID) bool {
	root, host := h.Root(), h.Host(id)
	if root == nil || host.Tree != root.ID() {
		return false
	}
	n, ok := root.Node(host.Node)
	return ok && n.Role == a11y.RoleWebView && n.ChildTree == id
}

func (w *Window) performAX(h *a11y.Hub, r axRequest) {
	if r.op >= 4 && r.op <= 7 {
		width, height := w.Size()
		e := ptypes.WheelEvent{X: width / 2, Y: height / 2, DeltaMode: ptypes.DeltaPage}
		switch r.op {
		case 4:
			e.DY = -0.7
		case 5:
			e.DY = 0.7
		case 6:
			e.DX = -0.7
		case 7:
			e.DX = 0.7
		}
		w.emit(e)
		return
	}
	m := h.Tree(r.ref.Tree)
	if m == nil {
		return
	}
	root := h.Root()
	host := h.Host(m.ID())
	if root == nil || m != root && !activeAXPage(h, m.ID()) {
		return
	}
	n, ok := m.Node(r.ref.Node)
	if !ok || n.States&(a11y.StateDisabled|a11y.StateInvisible) != 0 {
		return
	}
	editable := r.op == 1 && (n.Role.IsTextField() || n.States.Has(a11y.StateEditable))
	a := a11y.Action{Node: n.ID}
	switch r.op {
	case 1:
		if n.Actions&a11y.ActDefault != 0 {
			a.Kind = a11y.DoDefault
		} else if n.Actions&a11y.ActFocus != 0 {
			a.Kind = a11y.DoFocus
		} else {
			return
		}
		if editable && n.Actions&a11y.ActFocus != 0 {
			a.Kind = a11y.DoFocus
		}
	case 2, 3:
		if n.Actions&a11y.ActIncrement == 0 {
			return
		}
		a.Kind = a11y.DoIncrement
		if r.op == 3 {
			a.Kind = a11y.DoDecrement
		}
	default:
		return
	}
	// DOM focus can persist while the address bar owns the keyboard.
	// Never replay that editor when moving back into the page.
	sameEditorTree := m == root || root.Doc().Focus == host.Node
	if editable {
		w.TextInputGesture()
	}
	if m != root && !root.Do(a11y.Action{Node: host.Node, Kind: a11y.DoFocus}) {
		return
	}
	if editable && sameEditorTree && n.States.Has(a11y.StateFocused) {
		w.mu.Lock()
		w.tapAgain(float64(w.edState.Rect.Min.Y))
		w.mu.Unlock()
	}
	m.Do(a)
}
