package js

// cachedEval keeps the immutable bytecode and, for a single data expression,
// the offsets of the root lookup and the end of the property chain. The
// offsets fit in bytes because evalBody admits at most 128 words. No caller
// bindings, objects or access permissions are retained.
type cachedEval struct {
	body      *funcBody
	root, end uint8
}

// Recognize the compiler's exact completion sequence for reading a name
// with zero or more named properties. Also allow one assignment, either
// of that result to a name or of a name or small integer to a property.
func cacheEval(b *funcBody) cachedEval {
	e := cachedEval{body: b}
	c := b.code
	n := len(c) - 5
	if !b.isEval || b.nlocals != 1 || len(b.descs) != 1 || b.descs[0].size != 0 || len(b.descs[0].names) != 0 ||
		n < 4 || len(c) > 128 || c[0] != opPushScope || c[1] != 0 ||
		c[n] != opFPutLocalGetLocal || c[n+1] != 0 || c[n+2] != opGetLocal || c[n+3] != 0 || c[n+4] != opReturn {
		return e
	}

	root := 2
	if c[root] == opResolveName {
		if n < 9 || c[n-3] != opPutRef || c[n-2] != c[3] {
			return e
		}
		root += 2
		n -= 3
	}
	if c[root] != opGetName {
		return e
	}
	end := root + 2
	for end+3 <= n && c[end] == opGetProp {
		end += 3
	}
	if end != n && (root != 2 || n-end != 5 || (c[end] != opGetName && c[end] != opInt) || c[end+2] != opPutProp) {
		return e
	}
	e.root, e.end = uint8(root), uint8(end)
	return e
}

// Resolve an already present ordinary data cell. Do not initialize a lazy
// property, invoke a getter or look up a missing property on the prototype.
func evalOwn(o *Object, k PropertyKey, write bool) *Value {
	if o.class != classObject || o.flags&ofExotic != 0 || k.sym != nil || maybeIndex(k.name) {
		return nil
	}
	i := o.shape.lookup(k)
	if i < 0 {
		return nil
	}
	flags := o.shape.props[i].flags
	if flags&pAccessor != 0 || write && (flags&pWritable == 0 || o.flags&ofProtoWatched != 0) {
		return nil
	}
	cell := &o.slots[i]
	if cell.kind > KindObject {
		return nil
	}
	return cell
}

// Resolve in the current activation, never the one that compiled the
// body. A with-environment or a sloppy dynamic var forces normal eval.
func (rt *Runtime) evalCell(env *Env, k PropertyKey, write bool) *Value {
	for e := env; e != nil; e = e.parent {
		if e.with != nil || e.vars != nil {
			return nil
		}
		if d := e.desc; d != nil {
			for i, n := range d.names {
				if k.name == n {
					cell := &e.slots[i]
					if cell.kind > KindObject || write && d.consts[i] {
						return nil
					}
					return cell
				}
			}
		}
	}
	if b := rt.globalLex[k.name]; b != nil {
		if b.v.kind > KindObject || write && b.isConst {
			return nil
		}
		return &b.v
	}
	return evalOwn(rt.global, k, write)
}

// Try a cached direct eval only for strings with no host policy callbacks.
// A miss cannot have run JS, triggered an exception or changed any binding.
func (vm *vm) evalAccess(env *Env, ctx *evalContext, src string) (Value, bool) {
	rt := vm.rt
	key, ok := ctx.bodyKey(src)
	if !ok || rt.compileStringsHook != nil || rt.compileStringsCheck != nil || rt.interruptFlag.Load() != 0 {
		return Undefined, false
	}
	e := vm.evalBodies[key]
	if e.root == 0 || vm.sp+1+e.body.maxStack > len(vm.stack) || vm.reentry >= maxGoReentry || rt.callDepth >= rt.maxCallDepth {
		return Undefined, false
	}
	b := e.body
	c := b.code
	root, end := int(e.root), int(e.end)
	var write *Value
	if root == 4 {
		write = rt.evalCell(env, b.names[c[3]], true)
		if write == nil {
			return Undefined, false
		}
	}
	cell := rt.evalCell(env, b.names[c[root+1]], false)
	if cell == nil {
		return Undefined, false
	}
	v := *cell
	for i := root + 2; i < end; i += 3 {
		if v.kind != KindObject {
			return Undefined, false
		}
		cell = evalOwn(v.obj(), b.names[c[i+1]], false)
		if cell == nil {
			return Undefined, false
		}
		v = *cell
	}
	if write == nil && end != len(c)-5 {
		if v.kind != KindObject {
			return Undefined, false
		}
		write = evalOwn(v.obj(), b.names[c[end+3]], true)
		if write == nil {
			return Undefined, false
		}
		if c[end] == opInt {
			v = Int(int(c[end+1]))
		} else {
			cell = rt.evalCell(env, b.names[c[end+1]], false)
			if cell == nil {
				return Undefined, false
			}
			v = *cell
		}
	}

	// Preserve newSource's transient compilation charge and opPushScope.
	// Leave any memory check, interrupt or exception to the full eval.
	sourceBytes := sourceCharge(src)
	if !rt.canChargeFast(sourceBytes+allocEnv) || rt.interruptFlag.Load() != 0 {
		return Undefined, false
	}
	finish := rt.beginCompile()
	rt.alloc(sourceBytes)
	finish()
	rt.alloc(allocEnv)
	if write != nil {
		*write = v
	}
	return v, true
}
