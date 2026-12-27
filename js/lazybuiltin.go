package js

// Keep the pristine method even if script replaces the property before
// first use. MatchingBuiltin needs it for cross-realm calls.
type lazyBuiltin struct {
	rt     *Runtime
	name   string
	fn     nativeFn
	obj    *Object
	length uint8
	fast   uint8
	id     uint8
}

func (m *lazyBuiltin) ResolveLazy() (*Object, *Object) {
	if m.obj == nil {
		m.obj = m.rt.newNativeFunc(m.name, int(m.length), m.fn)
		m.obj.fn.fast = m.fast
		m.obj.fn.lazyID = m.id
	}
	return m.obj, nil
}

// Only initRealm registers these methods. IDs follow definition order,
// independent of which methods a page touches first.
func (rt *Runtime) defineLazyBuiltin(o *Object, name string, length int, fn nativeFn) {
	if len(rt.lazyBuiltins) >= 255 {
		rt.defineMethod(o, name, length, fn)
		return
	}
	m := &lazyBuiltin{rt: rt, name: name, length: uint8(length), fn: fn, id: uint8(len(rt.lazyBuiltins) + 1)}
	rt.lazyBuiltins = append(rt.lazyBuiltins, m)
	o.DefineLazyMethod(name, m, true, false, true)
}
