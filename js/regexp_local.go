package js

import "browser/js/regexp"

const localMatchCapacity = 4 // whole match and up to three unnamed captures

// A local may hold a private exec result if loading the local can only
// test its truthiness or read a literal index or own data field.
// Restrict this to function-scope registers. Temporaries, argument
// slots, captured variables and dynamic scopes are never candidates.
func (c *compiler) findMatchLocals() {
	if c.fc.isTopLevel || c.fs == nil || c.fs.top == nil {
		return
	}
	for _, k := range c.fc.names {
		if k.name == "exec" && k.sym == nil {
			c.markMatchLocals()
			return
		}
	}
}

// The call must store directly to the local. An assignment expression
// may leave one copy immediately consumed by a branch. The false-keep
// form for && can retain null but always pops a successful match.
func matchStore(code []int32) int32 {
	if len(code) >= 2 && (code[0] == opPutLocal || code[0] == opFPutLocalGetLocal) {
		return code[1]
	}
	if len(code) >= 5 && code[0] == opDup && code[1] == opPutLocal && matchBranch(code[3]) {
		return code[2]
	}
	return -1
}

func matchBranch(op int32) bool {
	return op == opJumpIfTrue || op == opJumpIfFalse || op == opJumpIfFalseKeep
}

// A result always owns these data properties. A method call, write,
// dynamic key or an unknown field might expose the array itself.
func (c *compiler) privateMatchRead(after []int32) bool {
	if len(after) == 0 {
		return false
	}
	switch after[0] {
	case opInt:
		return len(after) >= 3 && after[1] >= 0 && after[2] == opGetElem
	case opGetProp:
		if len(after) < 3 || uint(after[1]) >= uint(len(c.fc.names)) {
			return false
		}
		k := c.fc.names[after[1]]
		return k.sym == nil && (k.name == "index" || k.name == "input" || k.name == "groups" || k.name == "length")
	default:
		return matchBranch(after[0])
	}
}

// Run before fusion. Shifts outside the first 64 registers yield zero.
func (c *compiler) markMatchLocals() {
	var candidates, escapes uint64
	code := c.code
	for pc := 0; pc < len(code); pc += 1 + opInfo[code[pc]].n {
		switch code[pc] {
		case opCall:
			if code[pc+1] == 1 {
				if r := matchStore(code[pc+2:]); r >= 0 {
					candidates |= 1 << uint(r)
				}
			}
		case opGetLocal:
			if c.privateMatchRead(code[pc+2:]) {
				continue
			}
			escapes |= 1 << uint(code[pc+1])
		case opGetLocalChk:
			escapes |= 1 << uint(code[pc+1])
		}
	}
	for _, b := range c.fs.top.order {
		if b.loc == locReg && (b.kind == bVar || b.kind == bLet || b.kind == bConst) {
			if mask := (candidates &^ escapes) & (1 << uint(b.index)); mask != 0 {
				c.fc.rare().matchLocals |= mask
			}
		}
	}
}

// A missing index can expose the receiver through a prototype getter.
// The prototype guard is permanent once invalidated, so a match that
// could have escaped is never reused, even if the getter was removed.
// Numeric lastIndex, a string argument and an ordinary RegExp receiver
// rule out reentry between testing the guard and writing the result.
func (vm *vm) tryLocalExec(idx int) (bool, error) {
	rt := vm.rt
	f := &vm.frames[len(vm.frames)-1]
	if f.code.matchLocals == 0 || !rt.noIndexedProto {
		return false, nil
	}
	next := f.code.code[f.pc+2:]
	reg := matchStore(next)
	if reg < 0 || f.code.matchLocals&(1<<uint(reg)) == 0 ||
		next[0] == opDup && next[4] <= f.pc+5 {
		return false, nil
	}
	this, arg := vm.stack[idx+1], vm.stack[idx+2]
	if this.kind != KindObject || arg.kind != KindString {
		return false, nil
	}
	o := this.obj()
	if o.class != classRegExp || o.ex != nil || rt.rx == nil || o.shape != rt.rx.instShape ||
		o.shape.props[0].flags != pWritable || o.slots[0].kind != KindNumber {
		return false, nil
	}
	r := o.internal.(*regexpObj)
	flags := r.re.Flags()
	if flags.HasIndices || len(r.re.NamedGroupsShared()) != 0 || r.re.GroupCount() >= localMatchCapacity {
		return false, nil
	}
	s := arg.str()
	li := o.slots[0].num
	if !(li >= 0 && li <= float64(s.n)) || float64(int(li)) != li {
		return false, nil
	}
	// Ropes and uncached non-ASCII strings need budgeted, interruptible
	// flattening or UTF-16 conversion; fall back to regexpMatch, which
	// prepares them via searchASCII/searchUnits and caches the view on s.
	if (s.ascii && s.left != nil) || (!s.ascii && s.u == nil) {
		return false, nil
	}
	if err := rt.enterCall(); err != nil {
		return true, err
	}

	// Until the matcher returns, there are no JS calls, heap charges or
	// exceptions. Install the native record for errors and result building.
	update := flags.Global || flags.Sticky
	start := 0
	if update {
		start = int(li)
	}
	m := &rt.rx.m
	var ok bool
	var err error
	if s.ascii {
		ok, err = r.re.ExecASCIIInto(m, s.s, start)
	} else {
		ok, err = r.re.ExecInto(m, s.units(), start)
	}
	prior := vm.stack[f.lb+reg]
	v := Null
	if err == nil && !ok {
		if update {
			o.slots[0] = Int(0)
		}
		rt.retireMatch(prior)
		rt.callDepth--
	} else {
		state := rt.pushNative(rt.regexpExecFn, this)
		if err != nil {
			e := rt.regexpError(err)
			rt.popNative(state)
			return true, e
		}
		if update {
			o.slots[0] = Int(m.Indices[0][1])
		}
		rt.recordLegacyMatch(r, s, m)
		v = rt.replaceMatch(prior, s, m)
		rt.popNative(state)
	}
	// Consume Call 1 + PutLocal (4 words) or Call 1 + Dup + PutLocal
	// + a forward jump (7 words). The interpreter polls on backedges.
	vm.stack[f.lb+reg] = v
	clear(vm.stack[idx : idx+3])
	vm.sp = idx
	if next[0] == opDup {
		if ok == (next[3] == opJumpIfTrue) {
			if next[3] == opJumpIfFalseKeep {
				vm.stack[idx] = Null
				vm.sp++
			}
			f.pc = next[4]
		} else {
			f.pc += 7
		}
	} else {
		f.pc += 4
	}
	return true, nil
}

// Only arrays previously created here carry this runtime's tag. On a
// miss the old local will become null, so the array can be saved empty.
// Active results in other frames, including suspended generators, cannot
// be picked up from the spare slot.
func (x *rxState) privateMatch(prior Value) *Object {
	if x.matchTag != nil && prior.kind == KindObject && prior.obj().internal == x.matchTag {
		return prior.obj()
	}
	return nil
}

func (rt *Runtime) retireMatch(prior Value) {
	x := rt.rx
	if a := x.privateMatch(prior); a != nil && x.spare == nil {
		clear(a.elems)
		a.slots[1] = Undefined
		x.spare = a
	}
}

func (rt *Runtime) replaceMatch(prior Value, s *jsString, m *regexp.Match) Value {
	x := rt.rx
	a := x.privateMatch(prior)
	n := len(m.Indices)
	charge := n
	if a == nil {
		a = x.spare
		if a == nil {
			if x.matchTag == nil {
				x.matchTag = new(byte)
			}
			a = newObjectSlots(rt.regexpMatchShape(false), rt.arrayProto, 3)
			a.class = classArray
			a.internal = x.matchTag
			a.slots = a.slots[:3]
			a.elems = make([]Value, 0, localMatchCapacity)
			charge = localMatchCapacity
		}
		x.spare = nil
	}
	// Preserve the original allocation charge for repeated captures.
	// Even a reused result can allocate new substring backing stores.
	rt.alloc(allocObject + 32*charge)
	a.slots[0] = Int(m.Indices[0][0])
	a.slots[1] = strVal(s)
	if n < len(a.elems) {
		clear(a.elems[n:])
	}
	a.alen = uint32(n)
	a.elems = a.elems[:n]
	fillMatchCaptures(a.elems, s, m)
	return a.Value()
}
