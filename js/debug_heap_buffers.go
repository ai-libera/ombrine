package js

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"browser/js/syntax"
)

// HeapBuffer is a sampled path to one view or ArrayBuffer. Bytes is the
// visible byte length. Different views may share the same backing store.
type HeapBuffer struct {
	Path, Type string
	Bytes      int64
}

const (
	heapPathLimit = 16
	heapPathNodes = 256
	heapPathSlots = 2048
	heapPathName  = 40
	heapPathDepth = 4
)

func heapPathIdentifier(name string) bool {
	if len(name) == 0 || len(name) > heapPathName {
		return false
	}
	for i, r := range name {
		if i == 0 && !syntax.IsIDStart(r) || !syntax.IsIDPart(r) || r == '\u200c' || r == '\u200d' {
			return false
		}
	}
	return true
}

// Objects have no direct owner field and a script can swap prototypes.
// Require a shape reachable by existing transitions from this runtime's
// root. Dictionary shapes and long keys are intentionally out of scope.
func heapPathShape(root, shape *Shape) bool {
	if shape == nil || shape.dict || len(shape.props) > 32 {
		return false
	}
	for _, prop := range shape.props {
		if prop.key.sym != nil || len(prop.key.name) > heapPathName {
			return false
		}
		next := root.transition(prop.key, prop.flags)
		if next == nil {
			return false
		}
		root = next
	}
	return root == shape
}

func (rt *Runtime) heapBuffer(o *Object) *arrayBuffer {
	ab := abOf(o)
	if ab == nil || ab.detached || ab.shared || ab.hostOwned || o.Host() != nil ||
		o.proto != rt.arrayBufferProto || !heapPathShape(rt.emptyShape, o.shape) {
		return nil
	}
	return ab
}

// Start only at this realm's lexical globals and ordinary own global
// data slots. Never enumerate JS properties, follow prototypes or read
// bytes. Count skipped slots, including holes, against the work limit.
func (rt *Runtime) heapBuffers(deadline time.Time) []HeapBuffer {
	seen := map[*Object]bool{}
	var paths []HeapBuffer
	slots := heapPathSlots
	step := func() bool {
		slots--
		return slots >= 0 && len(seen) < heapPathNodes && len(paths) < heapPathLimit && time.Now().Before(deadline)
	}
	var visit func(string, Value, int)
	visit = func(path string, value Value, depth int) {
		if value.kind != KindObject {
			return
		}
		o := value.obj()
		if seen[o] || o.Host() != nil || o == rt.global {
			return
		}
		seen[o] = true
		switch o.class {
		case classArrayBuffer:
			if ab := rt.heapBuffer(o); ab != nil {
				paths = append(paths, HeapBuffer{strings.Clone(path), "ArrayBuffer", int64(len(ab.data))})
			}
			return
		case classTypedArray:
			ta := taOf(o)
			if ta != nil && o.proto == rt.typedArrayProtos[ta.kind] && heapPathShape(rt.emptyShape, o.shape) &&
				rt.heapBuffer(ta.buf) != nil {
				paths = append(paths, HeapBuffer{strings.Clone(path), taInfos[ta.kind].name, int64(ta.byteLength())})
			}
			return
		case classObject:
			if o.proto != rt.objectProto || !heapPathShape(rt.emptyShape, o.shape) {
				return
			}
		case classArray:
			if o.proto != rt.arrayProto || !heapPathShape(rt.arrayShape, o.shape) {
				return
			}
		default:
			return
		}
		if depth >= heapPathDepth || o.ex != nil || o.internal != nil {
			return
		}
		for i, child := range o.elems[:min(len(o.elems), 64)] {
			if !step() || o.class == classArray && uint32(i) >= o.alen {
				return
			}
			if child.kind == KindObject {
				visit(path+"["+strconv.Itoa(i)+"]", child, depth+1)
			}
		}
		for i, p := range o.shape.props[:min(len(o.slots), len(o.shape.props))] {
			if !step() {
				return
			}
			if p.flags&(pDeleted|pAccessor|pEnumerable) == pEnumerable && heapPathIdentifier(p.key.name) {
				visit(path+"."+p.key.name, o.slots[i], depth+1)
			}
		}
	}
	var names []string
	count := 0
	for name := range rt.globalLex {
		if count == 128 || !step() {
			break
		}
		count++
		if heapPathIdentifier(name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	for _, name := range names {
		if !step() {
			break
		}
		visit(name, rt.globalLex[name].v, 0)
	}
	// The host installs many Window properties before page script runs.
	// Sample the tail, reading only the global's own JS data slots.
	g := rt.global
	for i, n := min(len(g.slots), len(g.shape.props))-1, 0; i >= 0 && n < 256 && step(); i, n = i-1, n+1 {
		p := g.shape.props[i]
		if p.flags&(pDeleted|pAccessor|pEnumerable) == pEnumerable && p.key.sym == nil && heapPathIdentifier(p.key.name) {
			visit("globalThis."+p.key.name, g.slots[i], 0)
		}
	}
	return paths
}
