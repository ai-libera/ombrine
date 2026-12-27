package js

// Only enter for the infrequently dispatched numeric and iterator
// operations. No stack publication or frame reload on a successful step.
func (vm *vm) extraStep(f *frame, insns []int32, pc, sp int, op int32) (int, int, bool) {
	rt, stack := vm.rt, vm.stack
	switch op {
	case opFLocalFold:
		if n := foldLocal(insns[pc:], stack[f.lb:], stack[f.base:], f.code.consts); n != 0 {
			return pc + n, sp, true
		}
		stack[sp] = stack[f.lb+insns[pc+1]]
		return pc + 2, sp + 1, true
	case opGetIteratorV:
		if ov := stack[sp-1]; ov.kind == KindObject && rt.isPlainArray(ov.obj()) {
			stack[sp] = virtualIterator
			sp++
			pc++
			return pc, sp, true
		}
	case opDestructStep:
		// The iterator captured the original next method when
		// created. Recheck the live length and cell on every step.
		r := int(f.lb + insns[pc+1])
		n := &stack[r+1]
		if isVirtIter(*n) && stack[r+2] == valFalse {
			o := stack[r].obj()
			if i := int64(n.num); o.ex == nil && i < int64(o.alen) && i < int64(len(o.elems)) && o.elems[i].kind != kindEmpty {
				n.num++
				stack[sp] = o.elems[i]
				sp++
				pc += 2
				return pc, sp, true
			}
		}
	case opDestructClose:
		r := int(f.lb + insns[pc+1])
		if isVirtIter(stack[r+1]) && rt.arrayIterProtoNoReturn(rt.arrayIteratorProto) {
			stack[r+2] = valTrue
			pc += 2
			return pc, sp, true
		}
	case opTryExit:
		vm.truncateHandlers(len(vm.handlers) - 1)
		pc++
		return pc, sp, true
	case opTryEnter:
		vm.handlers = append(vm.handlers, handler{pc: int(insns[pc+1]), sp: sp, env: f.env})
		pc += 2
		return pc, sp, true
	}
	// A postfix expression keeps the original Number as its
	// result. Forward the updated value directly to a register
	// if possible. Conversion and BigInt still use runOne.
	if op == opToNumeric && stack[sp-1].kind == KindNumber {
		pc++
		if pc+2 < len(insns) && insns[pc] == opDup && (insns[pc+1] == opInc || insns[pc+1] == opDec) {
			x := stack[sp-1].num
			if insns[pc+1] == opInc {
				x++
			} else {
				x--
			}
			pc += 2
			switch insns[pc] {
			case opPutLocal, opFPutLocalGetLocal:
				stack[sp] = Value{}
				stack[f.lb+insns[pc+1]] = Number(x)
				pc += 2
			case opPutArg:
				stack[sp] = Value{}
				stack[f.base+insns[pc+1]] = Number(x)
				pc += 2
			default:
				stack[sp] = Number(x)
				sp++
			}
		}
		return pc, sp, true
	}

	return pc, sp, false
}
