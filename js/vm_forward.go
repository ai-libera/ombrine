package js

// For simple, parameterless forwarding functions the original actuals
// remain in the frame and arguments has no aliases. The register must be
// private, written only in the prologue, and read only as the last operand
// of a two-argument call. Reject implicit local uses. No call target is
// assumed, including at the second and later occurrences.
func (c *compiler) forwardLocalArguments() {
	fc, b, code := c.fc, c.fs.argsB, c.code
	if len(code) < 7 || len(code) > 256 || code[1] != opPutLocal || b == nil || b.loc != locReg || int32(b.index) != code[2] ||
		fc.nparams != 0 || !fc.simpleParams || len(fc.argMap) != 0 || fc.isGen || fc.isAsync || fc.isArrow || fc.isClassCtor {
		return
	}
	// The entire this.method.apply(this, arguments) wrapper already has
	// a single-dispatch rewrite that includes guarded property loads.
	if len(code) == 18 && code[3] == opThis {
		return
	}
	var loads []int
	for pc := 3; pc < len(code); pc += opInfo[code[pc]].n + 1 {
		switch code[pc] {
		case opGetLocal:
			if code[pc+1] != code[2] {
				continue
			}
			if pc+3 >= len(code) || code[pc+2] != opCall || code[pc+3] != 2 {
				return
			}
			loads = append(loads, pc)
		case opPutLocal, opSetLocal:
			if code[pc+1] == code[2] {
				return
			}
		case opGetEnv, opGetEnvChk, opGetGlobal, opGetMethod, opGetProp, opGetElem, opGetElemMethod,
			opCall, opThis, opUndef, opNull, opConst, opInt, opTrue, opFalse, opReturn, opPop, opDup,
			opJumpIfFalseKeep, opJumpIfTrueKeep, opJumpIfFalse, opJumpIfTrue, opJump, opSeq, opSne, opNot:
		default:
			return
		}
	}
	if len(loads) == 0 {
		return
	}
	code[0] = opDeferArguments
	for _, pc := range loads {
		code[pc] = opApplyArguments
	}
}

// The stack already contains [apply, target, thisArg]. Re-check the live
// callable identities after all getters. A replaced apply gets the actual
// arguments object. Once exposed, it stays materialized even if the intrinsic
// is restored. The ordinary call path then honors changed length and holes.
func (vm *vm) applyArguments(f *frame) (bool, error) {
	rt := vm.rt
	base, argc, at := int(f.base), int(f.argc), vm.sp-3
	if f.argsObj != nil || f.gen != nil || base < 0 || argc < 0 || argc > maxFastApplyArgs ||
		base+argc != int(f.lb) || at < int(f.lb)+f.code.nlocals || at+2+argc > len(vm.stack) ||
		rt.callDepth >= rt.maxCallDepth || rt.interruptFlag.Load() != 0 {
		return false, nil
	}
	stack := vm.stack
	apply, target := stack[at], stack[at+1]
	if apply.kind != KindObject || target.kind != KindObject || nativeHostReceiver(target) {
		return false, nil
	}
	if fd := apply.obj().fn; fd == nil || fd.kind != fkNative || fd.fast != fastFnApply || apply.obj().flags&ofCallable == 0 {
		return false, nil
	}
	fo := target.obj()
	if fd := fo.fn; fd == nil || !fd.plain || fd.kind != fkClosure || fo.flags&ofCallable == 0 {
		return false, nil
	}
	args := stack[base : base+argc]
	for _, v := range args {
		if v.kind == kindEmpty {
			return false, nil
		}
	}
	// A forwarded call can use the same shortcut as an ordinary
	// opCall. Keep the forwarding frame live. Neither the callee nor
	// the original arguments object is exposed on a hit.
	if fo.fn.code.inlineOp != inlineNone {
		if result, ok := vm.quickResult(fo.fn, stack[at+2], args, at+2+argc); ok {
			clear(stack[at+1 : vm.sp])
			stack[at] = result
			vm.sp = at + 1
			f.pc += 4 // opApplyArguments r, opCall 2
			return true, nil
		}
	}
	stack[at], stack[at+1] = target, stack[at+2]
	if argc == 0 {
		stack[at+2] = Value{}
	}
	copy(stack[at+2:], args)
	vm.sp = at + 2 + argc
	f.pc += 2 // pc of opCall
	return vm.pushAppliedClosure(f, fo, at, argc)
}
