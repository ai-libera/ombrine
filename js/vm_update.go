package js

// numericPropertyUpdate starts at dup, getprop. An own writable data
// slot also proves a plain read of that same key. All guards finish
// before mutation so the VM can restart at dup after any miss.
func numericPropertyUpdate(f *frame, c []int32, stack []Value, sp int) (int, int) {
	if len(c) < 8 {
		return 0, 0
	}
	o := stack[sp-1].obj()
	if o.flags&ofExotic != 0 {
		return 0, 0
	}
	read := &f.code.ics[c[3]]
	if o.shape != read.shape || o.shape.version != read.version || read.holder != nil {
		return 0, 0
	}
	slot := &o.slots[read.slot]
	if slot.kind != KindNumber {
		return 0, 0
	}
	old := slot.num
	at := 4
	postfix := c[at] == opToNumeric
	if postfix {
		if len(c) < 12 || c[5] != opDup || c[6] != opRot3 || c[8] != opFPutPropPop || c[7] != opInc && c[7] != opDec {
			return 0, 0
		}
		at += 3
	}
	var result float64
	put := at + 1
	switch c[at] {
	case opInc:
		result = old + 1
	case opDec:
		result = old - 1
	default:
		var rhs float64
		var value Value
		n := 2
		switch c[at] {
		case opGetArg:
			value = stack[f.base+c[at+1]]
		case opGetLocal:
			value = stack[f.lb+c[at+1]]
		case opInt:
			value = Number(float64(c[at+1]))
		case opConst:
			value = f.code.consts[c[at+1]]
		case opFArgGetProp, opFLocalGetProp, opFThisGetProp:
			r := f.this
			if c[at] == opFArgGetProp {
				r = stack[f.base+c[at+1]]
			}
			if c[at] == opFLocalGetProp {
				r = stack[f.lb+c[at+1]]
			}
			if c[at] == opFThisGetProp {
				n = 1
			}
			if r.kind != KindObject || len(c) < at+n+7 || c[at+n] != opGetProp {
				return 0, 0
			}
			right := r.obj()
			site := &f.code.ics[c[at+n+2]]
			if right.flags&ofExotic != 0 || right.shape != site.shape || right.shape.version != site.version || site.holder != nil {
				return 0, 0
			}
			value = right.slots[site.slot]
			n += 3
		default:
			return 0, 0
		}
		if value.kind != KindNumber || len(c) < at+n+4 {
			return 0, 0
		}
		rhs = value.num
		switch c[at+n] {
		case opAdd:
			result = old + rhs
		case opSub:
			result = old - rhs
		case opMul:
			result = old * rhs
		case opDiv:
			result = old / rhs
		default:
			return 0, 0
		}
		put += n
	}
	if (c[put] != opFPutPropPop && c[put] != opPutProp) || c[put+1] != c[2] {
		return 0, 0
	}
	write := &f.code.ics[c[put+2]]
	if write.shape != o.shape || write.version != o.shape.version || write.holder != nil || write.slot != read.slot {
		return 0, 0
	}
	if c[put] == opFPutPropPop {
		if put+3 >= len(c) || c[put+3] != opPop {
			return 0, 0
		}
		slot.num = result
		if postfix {
			stack[sp-1] = Number(old)
			return put + 4, 0
		}
		stack[sp-1] = Value{}
		return put + 4, 1
	}
	slot.num = result
	stack[sp-1] = Number(result)
	return put + 3, 0
}

// updateNumber matches only operations on Numbers. A zero width leaves
// the read, conversions and any user code to ordinary dispatch.
func updateNumber(f *frame, c []int32, stack []Value, old float64) (float64, int) {
	if len(c) < 2 {
		return 0, 0
	}
	var rhs float64
	at := 2
	switch c[0] {
	case opInc:
		return old + 1, 1
	case opDec:
		return old - 1, 1
	case opInt:
		rhs = float64(c[1])
	case opFLocalInt, opFArgInt, opGetArg, opGetLocal:
		base := f.lb
		if c[0] == opGetArg || c[0] == opFArgInt {
			base = f.base
		}
		v := stack[base+c[1]]
		if v.kind != KindNumber {
			return 0, 0
		}
		rhs = v.num
		if c[0] == opFLocalInt || c[0] == opFArgInt {
			if len(c) < 6 || c[2] != opInt || c[4] != opMul {
				return 0, 0
			}
			rhs = float64(rhs * float64(c[3]))
			at = 5
		}
	case opConst:
		v := f.code.consts[c[1]]
		if v.kind != KindNumber {
			return 0, 0
		}
		rhs = v.num
	default:
		return 0, 0
	}
	if at >= len(c) {
		return 0, 0
	}
	switch c[at] {
	case opAdd:
		return old + rhs, at + 1
	case opSub:
		return old - rhs, at + 1
	case opMul:
		return old * rhs, at + 1
	case opDiv:
		return old / rhs, at + 1
	}
	return 0, 0
}

// A computed update retains the receiver and Number key. A direct load
// requires a present dense entry. On any arithmetic miss the VM resumes
// with that original value, before evaluating the right-hand side.
func computedUpdate(f *frame, c []int32, stack []Value, sp int) (int, int) {
	if len(c) < 3 || c[1] != opDup2 || c[2] != opGetElem {
		return 0, 0
	}
	o := stack[sp-2].obj()
	x := stack[sp-1].num
	i := int(x)
	if uint(i) >= uint(len(o.elems)) || float64(i) != x || o.flags&ofExotic != 0 || o.elems[i].kind == kindEmpty {
		stack[sp], stack[sp+1] = stack[sp-2], stack[sp-1]
		return 2, 2
	}
	slot := &o.elems[i]
	if slot.kind == KindNumber {
		tail := c[3:]
		if len(tail) >= 6 && tail[0] == opToNumeric && tail[1] == opDup && tail[2] == opRot4 && (tail[3] == opInc || tail[3] == opDec) && tail[4] == opPutElem && tail[5] == opPop {
			stack[sp-2] = *slot
			if tail[3] == opInc {
				slot.num++
			} else {
				slot.num--
			}
			return 9, -1
		}
		if v, n := updateNumber(f, tail, stack, slot.num); n != 0 && len(tail) >= n+2 && tail[n] == opPutElem && tail[n+1] == opPop {
			slot.num = v
			stack[sp-2] = Value{}
			return 5 + n, -2
		}
	}
	stack[sp] = *slot
	return 3, 1
}

// A hit in a same-key writable own data cache also identifies the
// current read slot. These short statements have no live stack result.
func quickPropertyUpdate(o *Object, f *frame, c []int32, stack []Value) int {
	put := 5
	x := 1.0
	op := c[4]
	switch op {
	case opInc, opDec:
	case opGetArg, opGetLocal, opInt:
		if len(c) < 11 || c[6] != opAdd && c[6] != opSub {
			return 0
		}
		put = 7
		if op == opInt {
			x = float64(c[5])
		} else {
			base := f.lb
			if op == opGetArg {
				base = f.base
			}
			v := stack[base+c[5]]
			if v.kind != KindNumber {
				return 0
			}
			x = v.num
		}
		op = c[6]
	default:
		return 0
	}
	if c[put] != opFPutPropPop || c[put+1] != c[2] || c[put+3] != opPop {
		return 0
	}
	write := &f.code.ics[c[put+2]]
	if o.flags&ofExotic != 0 || o.shape != write.shape || o.shape.version != write.version || write.holder != nil {
		return 0
	}
	slot := &o.slots[write.slot]
	if slot.kind != KindNumber {
		return 0
	}
	if op == opInc || op == opAdd {
		slot.num += x
	} else {
		slot.num -= x
	}
	return put + 4
}
