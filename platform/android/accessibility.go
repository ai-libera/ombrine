//go:build linux || ios

package android

import (
	"bytes"
	"math"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"

	"browser/a11y"
	"browser/internal/geom"
	"browser/platform/internal/ptypes"
)

const (
	axVersion      = 1 // flat VoiceOver window
	axDeltaVersion = 2 // TalkBack virtual descendants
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
	mu               sync.Mutex
	version, session uint32
	wake             chan struct{}
	requests         chan msg
	ack              chan uint32
}

type axRequest struct {
	ref a11y.NodeRef
	op  uint32
}

func (b *axBridge) receive(m msg) {
	d := newDec(m.p)
	v := d.u32()
	if !d.ok || v != axVersion && v != axDeltaVersion {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if m.typ == sAccessibility {
		id := d.u32()
		if !d.ok || len(d.b) != 0 || v == axVersion && id > 1 {
			return
		}
		b.version, b.session = v, id
		select {
		case b.wake <- struct{}{}:
		default:
		}
		return
	}
	if b.session == 0 || b.version != v {
		return
	}
	if v == axDeltaVersion {
		if d.u32() != b.session || !d.ok {
			return
		}
		if m.typ == sAXAck && len(d.b) == 0 {
			select {
			case b.ack <- b.session:
			default:
			}
			return
		}
	}
	if m.typ == sAXAction && len(m.p) <= axText+28 {
		select {
		case b.requests <- m:
		default:
		}
	}
}

func (b *axBridge) subscription() (uint32, uint32) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.version, b.session
}

// The shell can subscribe before the UI installs its Hub.
func (w *Window) SetAccessibility(h *a11y.Hub, _ string) (func(), error) {
	b := &w.ax
	b.mu.Lock()
	b.wake = make(chan struct{}, 1)
	b.requests = make(chan msg, 32)
	b.ack = make(chan uint32, 1)
	b.wake <- struct{}{}
	b.mu.Unlock()
	stop, done := make(chan struct{}), make(chan struct{})
	go func() { defer close(done); w.serveAX(h, stop) }()
	return func() { close(stop); <-done }, nil
}

func (w *Window) serveAX(h *a11y.Hub, stop <-chan struct{}) {
	b := &w.ax
	var version, session uint32
	var notices chan axNotice
	var unsubscribe func()
	var ticker *time.Ticker
	var ticks <-chan time.Time
	var last axSnapshot
	var rootGen uint64
	var screen, pending bool
	var snapshot axDelta
	disable := func() {
		if ticker != nil {
			ticker.Stop()
			ticker = nil
			ticks = nil
			unsubscribe()
			notices = nil
			last = axSnapshot{}
			snapshot = axDelta{}
			pending = false
		}
	}
	defer func() { disable(); h.SetActive(false) }()
	for {
		select {
		case <-stop:
			return
		case <-w.runDone:
			return
		case <-b.wake:
			disable()
			version, session = b.subscription()
			if session == 0 {
				h.SetActive(false)
				continue
			}
			events := make(chan axNotice, 16)
			notices = events
			delta := version == axDeltaVersion
			unsubscribe = h.Subscribe(func(tree a11y.TreeID, evs []a11y.Event) {
				for _, e := range evs[:min(len(evs), 256)] {
					switch e.Kind {
					case a11y.EventLiveRegionChanged, a11y.EventAlert:
					case a11y.EventScrolled:
						if !delta {
							continue
						}
					case a11y.EventDocumentChanged, a11y.EventLoadComplete:
						if delta {
							continue
						}
					default:
						continue
					}
					m := h.Tree(tree)
					if m == nil {
						return
					}
					n := axNotice{
						ref:  a11y.NodeRef{Tree: tree, Node: e.Node},
						text: clipUTF8(e.Text, 1024), epoch: m.Doc().Epoch,
						scroll: e.Kind == a11y.EventScrolled,
						screen: e.Kind == a11y.EventDocumentChanged || e.Kind == a11y.EventLoadComplete,
					}
					select {
					case events <- n:
					default:
						return
					}
				}
			})
			screen = true
			interval := 125 * time.Millisecond
			if delta {
				interval = 80 * time.Millisecond
			}
			ticker = time.NewTicker(interval)
			ticks = ticker.C
			h.SetActive(true)
		case id := <-b.ack:
			if id == session {
				pending = false
			}
		case m := <-b.requests:
			d := newDec(m.p)
			if v, id := b.subscription(); v != version || id != session || session == 0 || d.u32() != version {
				continue
			}
			if version == axDeltaVersion {
				if d.u32() == session {
					w.axAction(h, snapshot, d)
				}
				continue
			}
			r := axRequest{a11y.NodeRef{Tree: a11y.TreeID(d.u32()), Node: a11y.NodeID(d.u64())}, d.u32()}
			if d.ok && len(d.b) == 0 && (last.visible[r.ref] || r.ref == (a11y.NodeRef{}) && r.op >= 4 && r.op <= 7) {
				w.performAX(h, r)
			}
		case <-ticks:
			if pending {
				continue
			}
			if version == axDeltaVersion {
				count := len(notices)
				if count == 0 && !snapshot.changed(h) {
					continue
				}
				next := axBuild(h, snapshot)
				if v, id := b.subscription(); v != version || id != session {
					continue
				}
				events, ok := next.takeNotices(h.Root(), notices, count)
				if !ok {
					continue
				}
				if data := next.delta(snapshot, session, events); data != nil {
					if !w.c.send(gAccessibility, data) {
						return
					}
					pending = true
				}
				snapshot = next
				continue
			}
			var live axNotice
			for range len(notices) {
				n := <-notices
				if !activeAXPage(h, n.ref.Tree) {
					continue
				}
				if n.screen {
					screen = true
				} else {
					live = n
				}
			}
			root := h.Root()
			if root == nil {
				continue
			}
			rg, pg := root.Generation(), uint64(0)
			if page := h.Tree(last.page); page != nil {
				pg = page.Generation()
			}
			// Geometry-only updates need not carry events.
			if !screen && live.ref.Tree == 0 && rg == rootGen && pg == last.pageGen {
				continue
			}
			rootGen = rg
			width, height := w.Size()
			next := snapshotAX(h, root, geom.RectXYWH(0, 0, float64(width), float64(height)))
			screen = screen || next.page != last.page
			announcement := ""
			if live.ref.Tree != 0 && live.ref.Tree == next.page {
				if page := h.Tree(next.page); page != nil && page.Doc().Epoch == live.epoch {
					if n, ok := page.Node(live.ref.Node); ok && !axPassword(&n) {
						announcement = clipUTF8(live.text, 1024)
						if announcement == "" {
							announcement = clipUTF8(n.Name, 1024)
						}
					}
				}
			}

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
				if axPassword(n) {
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
	if axPassword(n) {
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
	w.dispatchAX(h, root, m, n, a, editable)
}

// Both shells must return keyboard ownership to the page before
// activating a field. Exploration alone must not move keyboard focus.
func (w *Window) dispatchAX(h *a11y.Hub, root, m *a11y.Mirror, n a11y.Node, a a11y.Action, activate bool) bool {
	var host a11y.NodeID
	for cur, depth := m, 0; cur != root; depth++ {
		if depth >= 32 {
			return false
		}
		ref := h.Host(cur.ID())
		parent := h.Tree(ref.Tree)
		if parent == nil {
			return false
		}
		node, ok := parent.Node(ref.Node)
		if !ok || node.ChildTree != cur.ID() {
			return false
		}
		host = ref.Node
		cur = parent
	}
	if activate {
		w.TextInputGesture()
	}
	sameEditorTree := m == root || root.Doc().Focus == host
	switch a.Kind {
	case a11y.DoDefault, a11y.DoFocus, a11y.DoSetValue, a11y.DoSetSelection, a11y.DoIncrement, a11y.DoDecrement:
		if m != root && !root.Do(a11y.Action{Node: host, Kind: a11y.DoFocus}) {
			return false
		}
	}
	if !m.Do(a) {
		return false
	}
	// Autofocus and Back can leave DOM focus intact with the IME hidden.
	editable := n.Role.IsTextField() || n.States.Has(a11y.StateEditable)
	if activate && sameEditorTree && editable && !n.States.Has(a11y.StateReadOnly) && m.Doc().Focus == n.ID {
		w.mu.Lock()
		if w.imeShown {
			w.reopenEditorLocked()
		}
		w.mu.Unlock()
	}
	return true
}

// Only consume events that preceded this snapshot, and only if the
// chrome still points to the same page.
func (s axDelta) takeNotices(root *a11y.Mirror, notices <-chan axNotice, count int) ([]axNotice, bool) {
	if root != nil && s.generations[root.ID()] != root.Generation() {
		return nil, false
	}
	var events []axNotice
	for range count {
		events = append(events, <-notices)
	}
	return events, true
}

// Check the graft again at dispatch: a tab switch may have overtaken the
// last update. Never look up a tree ID supplied by the shell.
func (w *Window) axAction(h *a11y.Hub, s axDelta, d *dec) bool {
	rec, ok := s.nodes[d.i32()]
	op, start, end := d.i32(), d.i32(), d.i32()
	str := d.str(axText)
	if !ok || !d.ok || len(d.b) != 0 || !utf8.ValidString(str) || op <= 0 || op > 255 {
		return false
	}
	m := h.Tree(rec.ref.Tree)
	if m == nil || m.Doc().Epoch != s.epochs[rec.ref.Tree] {
		return false
	}
	root := h.Root()
	if root == nil {
		return false
	}
	n, ok := m.Node(rec.ref.Node)
	if !ok || n.Role != rec.role || axPassword(&n) != rec.password || n.States&(a11y.StateDisabled|a11y.StateInvisible) != 0 {
		return false
	}
	a := a11y.Action{Kind: a11y.ActionKind(op), Node: n.ID}
	var need a11y.ActionSet
	switch op {
	case axForward, axBackward:
		if rec.actions&a11y.ActIncrement != 0 {
			a.Kind = a11y.DoIncrement
			if op == axBackward {
				a.Kind = a11y.DoDecrement
			}
			need = a11y.ActIncrement
			break
		}
		if n.Role != a11y.RoleRootWebArea && n.Role != a11y.RoleTabList && n.Role != a11y.RoleMenu {
			return false
		}
		if m != root && !activeAXPage(h, m.ID()) {
			return false
		}
		r := rec.rect
		// The engine resolves pages in CSS pixels at the current zoom.
		// Keep some overlap so lines crossing the edge remain readable.
		dy := .8
		if op == axBackward {
			dy = -dy
		}
		w.emit(ptypes.WheelEvent{X: int(r.Min.X + r.W()/2), Y: int(r.Min.Y + r.H()/2), DY: dy, DeltaMode: ptypes.DeltaPage})
		return true
	default:
		switch a.Kind {
		case a11y.DoDefault:
			need = a11y.ActDefault
		case a11y.DoFocus:
			need = a11y.ActFocus
		case a11y.DoSetValue:
			need = a11y.ActSetValue
			a.Str = str
		case a11y.DoSetSelection:
			if rec.password || start < 0 || end < 0 || start > rec.length || end > rec.length {
				return false
			}
			need = a11y.ActSetValue
			a.Start, a.End = start, end
		case a11y.DoExpand, a11y.DoCollapse:
			need = a11y.ActExpand
		case a11y.DoShowContextMenu:
			need = a11y.ActShowMenu
		case a11y.DoScrollIntoView:
			need = a11y.ActScrollIntoView
		default:
			return false
		}
	}
	if need == a11y.ActSetValue && n.States.Has(a11y.StateReadOnly) {
		return false
	}
	if rec.actions&need == 0 {
		return false
	}
	return w.dispatchAX(h, root, m, n, a, a.Kind == a11y.DoDefault)
}
