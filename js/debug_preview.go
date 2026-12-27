package js

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// DebugPreview is a detached, bounded snapshot of an object or property.
// Children contain sampled own enumerable properties, never live values.
type DebugPreview struct {
	Name, Value string
	Children    []DebugPreview
}

const (
	debugPreviewNodes = 64
	debugPreviewDepth = 3
	debugPreviewWidth = 12
	debugPreviewScan  = 32
	debugPreviewBytes = 128 // per string, at most 16 KiB for a whole capture
)

// DebugPreviews captures objects among the first 32 arguments on the
// runtime goroutine. Each root's Name is its zero-based argument index,
// including any skipped primitives. The result is safe to pass across
// goroutines.
func (rt *Runtime) DebugPreviews(args []Value) []DebugPreview {
	p := debugPreviewCapture{vm: rt.vm, remaining: debugPreviewNodes}
	var out []DebugPreview
	for i, v := range args[:min(len(args), debugPreviewScan)] {
		if v.kind == KindObject {
			out = p.appendObject(out, strconv.Itoa(i), v)
		}
	}
	return out
}

// DebugObservePromise marks a native promise as handled and schedules a
// single inspector callback as a reaction, even if it already settled.
// No then, constructor or species lookup occurs. Both registration and
// the callback run on the runtime goroutine. Snapshot the result there
// and keep the callback small, since the promise may remain pending.
func (rt *Runtime) DebugObservePromise(p *Object, settled func(fulfilled bool, v Value)) bool {
	if settled == nil || promiseOf(p) == nil {
		return false
	}
	rt.performThen(p, Undefined, Undefined, nil, func(v Value, rejected bool) error {
		settled(!rejected, v)
		return nil
	})
	return true
}

func cloneDebugPreviews(in []DebugPreview) []DebugPreview {
	out := slices.Clone(in)
	for i := range out {
		out[i].Children = cloneDebugPreviews(out[i].Children)
	}
	return out
}

type debugPreviewCapture struct {
	vm        *vm
	remaining int
	path      [debugPreviewDepth]*Object
}

func (p *debugPreviewCapture) appendObject(out []DebugPreview, name string, v Value) []DebugPreview {
	if v.kind != KindObject || p.remaining == 0 {
		return out
	}
	// Reserve space for other arguments or bindings if one object branches.
	return append(out, p.node(name, v, 0, max(0, p.remaining-24)))
}

func previewText(s string) string {
	if len(s) <= debugPreviewBytes {
		return strings.Clone(strings.ToValidUTF8(s, "?"))
	}
	end := debugPreviewBytes - len("…")
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return strings.ToValidUTF8(s[:end], "?") + "…"
}

func (p *debugPreviewCapture) node(name string, v Value, depth, reserve int) DebugPreview {
	p.remaining--
	row := DebugPreview{Name: previewText(name)}
	if v.kind == kindAccessor {
		row.Value = "[Accessor]"
		return row
	}
	if v.kind != KindObject {
		row.Value = previewText(p.vm.debugValue(v))
		return row
	}
	o := v.obj()
	if slices.Contains(p.path[:depth], o) {
		row.Value = "[Circular]"
		return row
	}
	if o.class == classHost || o.x != nil && o.x.host != nil {
		row.Value = "Host object"
		return row
	}
	switch o.class {
	case classArray:
		row.Value = "Array(" + strconv.FormatUint(uint64(o.alen), 10) + ")"
	case classProxy:
		row.Value = "Proxy"
	case classPromise:
		row.Value = "Promise"
	case classMap:
		row.Value = "Map"
	case classSet:
		row.Value = "Set"
	default:
		row.Value = v8ClassName(o) // built-in tag, no Symbol.toStringTag lookup
	}
	// Do not dispatch any exotic operation or inspect host state,
	// prototypes, private fields or typed array buffers.
	if o.shape == nil || o.ex != nil || o.class != classObject && o.class != classArray {
		return row
	}
	if depth == debugPreviewDepth {
		if len(o.elems) != 0 || len(o.slots) != 0 {
			row.Value += " …"
		}
		return row
	}
	p.path[depth] = o
	// Read a prefix of each storage area directly. Even the ordinary
	// descriptor helpers can resolve a lazy accessor or build a full
	// key list. A sparse array's logical length never controls the work.
	truncated := len(o.elems) > debugPreviewScan || len(o.shape.props) > debugPreviewScan
	for i, elem := range o.elems[:min(len(o.elems), debugPreviewScan)] {
		if o.class == classArray && uint32(i) >= o.alen {
			break
		}
		if elem.kind == kindEmpty {
			continue
		}
		if p.remaining == reserve || len(row.Children) == debugPreviewWidth {
			truncated = true
			break
		}
		row.Children = append(row.Children, p.node(strconv.Itoa(i), elem, depth+1, reserve))
	}
	for i, prop := range o.shape.props[:min(len(o.shape.props), len(o.slots), debugPreviewScan)] {
		if prop.flags&(pDeleted|pEnumerable) != pEnumerable || prop.key.sym != nil {
			continue
		}
		if p.remaining == reserve || len(row.Children) == debugPreviewWidth {
			truncated = true
			break
		}
		slot := o.slots[i]
		if prop.flags&pAccessor != 0 {
			slot = Value{kind: kindAccessor}
		}
		row.Children = append(row.Children, p.node(prop.key.name, slot, depth+1, reserve))
	}
	if truncated {
		row.Value += " …"
	}
	return row
}
