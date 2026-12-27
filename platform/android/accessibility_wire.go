//go:build linux || ios

package android

import (
	"bytes"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"browser/a11y"
	"browser/internal/geom"
)

// Virtual descendants use session-local IDs and parent-before-child deltas.
const (
	axNodes    = 1024
	axBytes    = 768 << 10
	axText     = 8192
	axForward  = 101
	axBackward = 102
)

type axRecord struct {
	ref      a11y.NodeRef
	data     []byte
	rect     geom.Rect
	actions  a11y.ActionSet
	role     a11y.Role
	length   int
	password bool
}

type axDelta struct {
	ids         map[a11y.NodeRef]int
	nodes       map[int]axRecord
	order       []int
	focus, next int
	epochs      map[a11y.TreeID]uint64
	scroll      map[a11y.NodeRef]geom.Point
	generations map[a11y.TreeID]uint64
}

func (s axDelta) changed(h *a11y.Hub) bool {
	root := h.Root()
	if root == nil {
		return len(s.order) > 0
	}
	if _, ok := s.generations[root.ID()]; !ok {
		return true
	}
	for id, g := range s.generations {
		if m := h.Tree(id); m == nil || m.Generation() != g {
			return true
		}
	}
	return false
}

func axPassword(n *a11y.Node) bool {
	return n.States.Has(a11y.StateProtected) || strings.EqualFold(n.InputType, "password")
}

func axEncode(n *a11y.Node, ref a11y.NodeRef, id, parent int, r geom.Rect, page bool) axRecord {
	a := n.Actions
	password := axPassword(n)
	name, desc, value := clipUTF8(n.Name, 1024), clipUTF8(n.Description, 1024), clipUTF8(n.Value, axText)
	start, end := int(n.SelStart), int(n.SelEnd)
	if password {
		value, desc, start, end = "", "", -1, -1
		if n.NameFrom == a11y.NameFromValue || n.NameFrom == a11y.NameFromContents {
			name = ""
		}
	}
	if page && (a&a11y.ActDefault != 0 || n.Role.IsText()) {
		a |= a11y.ActShowMenu
	}
	if n.States&(a11y.StateExpanded|a11y.StateCollapsed) != 0 {
		a |= a11y.ActExpand
	}
	if n.States.Has(a11y.StateDisabled) {
		a = 0
	}
	if n.States.Has(a11y.StateReadOnly) || (!n.Role.IsTextField() && !n.States.Has(a11y.StateEditable)) {
		a &^= a11y.ActSetValue
	}
	e := new(enc).i32(id).i32(parent).str(n.Role.String()).str(name).str(desc).str(value).
		u64(uint64(n.States)).u32(uint32(a)).i32(int(math.Floor(r.Min.X))).i32(int(math.Floor(r.Min.Y))).
		i32(int(math.Ceil(r.Max.X))).i32(int(math.Ceil(r.Max.Y))).i32(start).i32(end).
		i32(int(n.RowCount)).i32(int(n.ColCount)).i32(int(n.RowIndex)).i32(int(n.ColIndex)).i32(int(n.RowSpan)).i32(int(n.ColSpan)).
		bool(password).bool(n.HasRange)
	for _, v := range []float64{n.ValueMin, n.ValueMax, n.ValueNow} {
		e.u32(math.Float32bits(float32(v)))
	}
	return axRecord{ref, e.b, r, a, n.Role, utf8.RuneCountInString(value), password}
}

// Visit clipped ancestors too: an overflowing child can still be visible.
// Never hold two mirror locks, or take the hub lock inside Read.
func axBuild(h *a11y.Hub, old axDelta) axDelta {
	s := axDelta{epochs: make(map[a11y.TreeID]uint64), scroll: make(map[a11y.NodeRef]geom.Point), ids: make(map[a11y.NodeRef]int), nodes: make(map[int]axRecord), next: old.next, generations: make(map[a11y.TreeID]uint64)}
	type graft struct {
		tree          a11y.TreeID
		parent, depth int
	}
	root := h.Root()
	if root == nil {
		return s
	}
	todo := []graft{{root.ID(), 0, 0}}
	budget, room := 65536, axBytes
	var window geom.Rect
	for len(todo) > 0 && budget > 0 && len(s.order) < axNodes && len(s.generations) < 32 {
		g := todo[0]
		todo = todo[1:]
		if _, ok := s.generations[g.tree]; ok {
			continue
		}
		m := h.Tree(g.tree)
		if m == nil {
			continue
		}
		m.Read(func(v a11y.View) {
			s.generations[g.tree] = v.Generation()
			doc := v.Doc()
			s.epochs[g.tree] = doc.Epoch
			if m != root {
				s.scroll[a11y.NodeRef{Tree: g.tree, Node: doc.Root}] = geom.Pt(doc.ScrollX, doc.ScrollY)
			}
			if m == root {
				window = geom.RectXYWH(0, 0, doc.ViewW, doc.ViewH)
			}
			clip := window
			if c := v.Clip(); !c.Empty() {
				clip = clip.Intersect(c)
			}
			seen := make(map[a11y.NodeID]bool)
			var visit func(a11y.NodeID, int, int)
			visit = func(key a11y.NodeID, parent, depth int) {
				budget--
				n := v.Node(key)
				if n == nil || seen[key] || depth >= 96 || n.States.Has(a11y.StateInvisible) {
					return
				}
				seen[key] = true
				r := v.ToWindow(n.Bounds).Intersect(clip)
				if key == doc.Root {
					r = clip
				}
				if r.W() > 0 && r.H() > 0 && (!n.States.Has(a11y.StateOffscreen) || key == doc.Root) {
					ref := a11y.NodeRef{Tree: g.tree, Node: key}
					id := old.ids[ref]
					if id == 0 || old.epochs[g.tree] != doc.Epoch {
						if s.next >= math.MaxInt32-1 {
							return
						}
						s.next++
						id = s.next
					}
					rec := axEncode(n, ref, id, parent, r, m != root)
					if len(rec.data) > room {
						budget = 0
						return
					}
					room -= len(rec.data)
					s.ids[ref], s.nodes[id] = id, rec
					s.order = append(s.order, id)
					if doc.Focus == key && (m == root || s.nodes[s.focus].role == a11y.RoleWebView || s.focus == 0) {
						s.focus = id
					}
					parent = id
				}
				if axPassword(n) {
					return
				}
				if n.ChildTree != 0 && len(todo) < 32 {
					todo = append(todo, graft{n.ChildTree, parent, depth + 1})
				}
				for _, child := range n.Children {
					if budget <= 0 || len(s.order) >= axNodes {
						break
					}
					visit(child, parent, depth+1)
				}
			}
			visit(doc.Root, g.parent, g.depth)
		})
	}
	return s
}

type axNotice struct {
	ref            a11y.NodeRef
	text           string
	scroll, screen bool
	epoch          uint64
}

func (s axDelta) delta(old axDelta, session uint32, events []axNotice) []byte {
	var changed []int
	for _, id := range s.order {
		if !bytes.Equal(s.nodes[id].data, old.nodes[id].data) {
			changed = append(changed, id)
		}
	}
	var notices []axNotice
	for ref, pos := range s.scroll {
		if last, ok := old.scroll[ref]; ok && last != pos && s.ids[ref] != 0 && len(notices) < 8 {
			notices = append(notices, axNotice{ref: ref, scroll: true})
		}
	}
	for _, ev := range events {
		if id := s.ids[ev.ref]; id != 0 && ev.epoch == s.epochs[ev.ref.Tree] && !s.nodes[id].password && len(notices) < 8 {
			notices = append(notices, ev)
		}
	}
	if len(changed) == 0 && len(notices) == 0 && old.focus == s.focus && slices.Equal(old.order, s.order) {
		return nil
	}
	e := new(enc).u32(axDeltaVersion).u32(session).i32(s.focus).i32(len(s.order))
	for _, id := range s.order {
		e.i32(id)
	}
	e.i32(len(changed))
	for _, id := range changed {
		e.b = append(e.b, s.nodes[id].data...)
	}
	e.i32(len(notices))
	for _, ev := range notices {
		e.i32(s.ids[ev.ref]).bool(ev.scroll).str(clipUTF8(ev.text, 1024))
	}
	return e.b
}
