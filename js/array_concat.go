package js

// concatDense copies a bounded list of arrays into a single allocation.
// The ordinary constructor and spreadability guards exclude user code.
// With no inherited indexes, copying a hole also preserves its absence.
// Limit the total length to stay below the first 65536-element poll.
func (rt *Runtime) concatDense(o *Object, args []Value) (*Object, error) {
	if !rt.noIndexedProto || !fastArray(o) || len(args) > 32 || len(o.elems) >= 65536 ||
		rt.callDepth >= rt.maxCallDepth || rt.interruptFlag.Load() != 0 || !rt.plainSpecies(o) {
		return nil, nil
	}
	key := SymKey(SymIsConcatSpreadable)
	if o.shape.lookup(key) >= 0 || rt.arrayProto.shape.lookup(key) >= 0 || rt.objectProto.shape.lookup(key) >= 0 {
		return nil, nil
	}
	n := len(o.elems)
	for _, v := range args {
		if v.kind != KindObject {
			return nil, nil
		}
		p := v.obj()
		if !fastArray(p) || p.proto != rt.arrayProto || p.shape.lookup(key) >= 0 || len(p.elems) >= 65536-n {
			return nil, nil
		}
		n += len(p.elems)
	}
	a, _ := rt.arrayCreate(0, nil)
	if err := rt.chargeMem(n * 32); err != nil {
		return nil, err
	}
	a.elems = make([]Value, n)
	i := copy(a.elems, o.elems)
	for _, v := range args {
		i += copy(a.elems[i:], v.obj().elems)
	}
	a.alen = uint32(n)
	return a, nil
}
