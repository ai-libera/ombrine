package js

// fillTail recognizes a counted store with an invariant right hand side.
// lengthBranch already checked the read of .length and that i < length. Enter at
// the body and resume at the corresponding back edge if polling is due.
// No code can observe the private counter while these guarded stores run.
func (vm *vm) fillTail(f *frame, code []int32, pc int, o *Object, num float64) int {
	b := code[pc:]
	// The ten-word header is followed by load array, load index,
	// load invariant, put/pop, increment and store index, jump to header.
	idx := b[1]
	if b[10] != opFLocalLocal || b[11] != b[3] || b[13] != idx ||
		b[16] != opPutElem || b[17] != opPop || b[18] != opFIncLocal || b[19] != idx ||
		b[20] != opInc || b[21] != opPutLocal || b[22] != idx || b[23] != opJump || int(b[24]) != pc {
		return 0
	}
	rt := vm.rt
	i := int(num)
	if uint(i) >= uint(len(o.elems)) || float64(i) != num || !fastArray(o) || o.proto != rt.arrayProto || !rt.noIndexedProto {
		return 0
	}
	// Pair fusion may rewrite the index load, but the original operand
	// and right-hand load remain in the instruction stream.
	if b[12] != opGetLocal && b[12] != opFLocalInt && b[12] != opFLocalLocal && b[12] != opFLocalArg {
		return 0
	}
	var v Value
	switch b[14] {
	case opInt:
		v = Int(int(b[15]))
	case opConst:
		v = f.code.consts[b[15]]
	case opGetLocal:
		if b[15] == idx {
			return 0
		}
		v = vm.stack[f.lb+b[15]]
	case opGetArg:
		v = vm.stack[f.base+b[15]]
	default:
		return 0
	}
	// fastArray guarantees that backing length equals logical length.
	// Prototype and shape checks permit both replacements and holes.
	for i < len(o.elems) {
		o.elems[i] = v
		i++
		if rt.interruptFlag.Load() != 0 {
			vm.stack[f.lb+idx].num = float64(i)
			return pc + 23
		}
	}
	vm.stack[f.lb+idx].num = float64(i)
	return pc + 25
}

// lengthBranch consumes a local index compared with the intrinsic
// length of an array or string, with a forward jump on false.
func (vm *vm) lengthBranch(f *frame, code []int32, pc int) int {
	b := code[pc:]
	if len(b) < 10 || b[4] != opGetProp || b[7] != opFLtJumpF || b[8] != opJumpIfFalse || int(b[9]) <= pc+8 {
		return 0
	}
	i, seq := vm.stack[f.lb+b[1]], vm.stack[f.lb+b[3]]
	if k := f.code.names[b[5]]; i.kind != KindNumber || k.sym != nil || k.name != "length" {
		return 0
	}
	var n float64
	switch seq.kind {
	case KindString:
		n = float64(seq.str().n)
	case KindObject:
		o := seq.obj()
		if o.class != classArray || o.ex != nil {
			return 0
		}
		n = float64(o.alen)
		if int(b[9]) == pc+25 && len(b) > 25 && i.num < n {
			if next := vm.fillTail(f, code, pc, o, i.num); next != 0 {
				return next
			}
		}
	default:
		return 0
	}
	if i.num < n {
		return pc + 10
	}
	return int(b[9])
}
