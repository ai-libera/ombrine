package style

import (
	"browser/css"
	"browser/dom"
)

// Counts are shared by all children. Indexes change only after the edit.
// Keep the original parent since removal detaches a node before notification.
type siblingInput struct {
	parent, indexed *dom.Node // nil indexed for sibling-count()
}

type siblingReader struct {
	node   *dom.Node
	pseudo bool // pseudo styles are evicted as a set
}

// A query can read an ancestor's position. Link each read both ways so
// eviction unhooks just that reader, even after a move or a size change.
type siblingRead struct {
	input      siblingInput
	reader     siblingReader
	prev, next *siblingRead // readers of this input
	more       *siblingRead // other inputs of this reader
}

type siblingDeps struct {
	readers  map[siblingInput]*siblingRead
	inputs   map[siblingReader]*siblingRead
	indexes  map[*dom.Node]int
	current  siblingReader
	edges    int
	overflow bool
	steps    int
}

const (
	maxSiblingReads = 1 << 18
	maxReaderInputs = 64
)

func (r *Resolver) trackSiblings(n *dom.Node, pseudo bool) {
	d := &r.siblings
	d.current = siblingReader{n, pseudo}
	if !pseudo {
		d.forget(d.current)
	}
	r.Engine.ObserveSiblingReads(r.onSibling)
}

func (r *Resolver) endSiblings() {
	r.Engine.ObserveSiblingReads(nil)
	r.siblings.current = siblingReader{}
}

func (d *siblingDeps) add(el css.Element, op css.CalcOp) {
	n := Node(el)
	if d.overflow || n == nil || n.Parent == nil {
		return
	}
	key := siblingInput{parent: n.Parent}
	if op == css.CalcSiblingIndex {
		key.indexed = n
	}
	who := d.current
	head := d.inputs[who]
	k := 0
	for a := head; a != nil; a = a.more {
		if a.input == key {
			return
		}
		k++
	}
	if k >= maxReaderInputs || d.edges >= maxSiblingReads {
		// A subsequent element edit must flush even if the missing edge
		// belongs to a different parent from every recorded read.
		d.overflow = true
		return
	}
	if d.inputs == nil {
		d.inputs = make(map[siblingReader]*siblingRead)
		d.readers = make(map[siblingInput]*siblingRead)
		d.indexes = make(map[*dom.Node]int)
	}
	a := &siblingRead{input: key, reader: who, more: head, next: d.readers[key]}
	if a.next != nil {
		a.next.prev = a
	}
	d.inputs[who], d.readers[key] = a, a
	if key.indexed != nil {
		d.indexes[key.parent]++
	}
	d.edges++
}

func (d *siblingDeps) forget(who siblingReader) {
	for a := d.inputs[who]; a != nil; a = a.more {
		key := a.input
		if a.prev != nil {
			a.prev.next = a.next
		} else if a.next != nil {
			d.readers[key] = a.next
		} else {
			delete(d.readers, key)
		}
		if a.next != nil {
			a.next.prev = a.prev
		}
		if key.indexed != nil {
			d.indexes[key.parent]--
			if d.indexes[key.parent] == 0 {
				delete(d.indexes, key.parent)
			}
		}
		d.edges--
	}
	delete(d.inputs, who)
}

func (r *Resolver) clearPseudo(n *dom.Node) {
	delete(r.pseudo, n)
	r.siblings.forget(siblingReader{n, true})
}

// Bound total sibling work between style reads, including repeated edits
// to the same long list before the next flush.
func (r *Resolver) siblingStep() bool {
	r.siblings.steps++
	if r.siblings.steps > maxAnchorWalk {
		r.clean = false
	}
	return r.clean
}

func (r *Resolver) invalidateSiblingReads(parent, next *dom.Node) {
	d := &r.siblings
	if d.overflow {
		r.clean = false
		return
	}
	if d.edges == 0 {
		return
	}
	r.invalidateInput(siblingInput{parent: parent})
	for s := next; s != nil && d.indexes[parent] != 0 && r.siblingStep(); s = s.NextSibling {
		r.invalidateInput(siblingInput{parent: parent, indexed: s})
	}
}

func (r *Resolver) invalidateInput(key siblingInput) {
	d := &r.siblings
	// Once queued, a reader needs no further notifications until recomputed.
	for a := d.readers[key]; a != nil && r.siblingStep(); a = d.readers[key] {
		who := a.reader
		d.forget(who)
		if who.pseudo {
			r.dropPseudo(who.node)
		} else {
			r.markRestyle(who.node, false)
		}
	}
}
