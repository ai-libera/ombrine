package js

// stepGenerator is the non-reentrant case of the original generator next
// method in iterStepValues. Leave depth, stack growth and interrupts to
// ordinary dispatch when they could change the result.
func (vm *vm) stepGenerator(it Value, sp int) (Value, bool) {
	if it.kind != KindObject || it.obj().class != classGenerator {
		return Undefined, false
	}
	g, ok := it.obj().internal.(*generator)
	rt := vm.rt
	if !ok || g.state != genSuspendedYield || g.lastOp != opYield ||
		rt.callDepth >= rt.maxCallDepth || vm.reentry >= maxGoReentry || rt.interruptFlag.Load() != 0 ||
		len(vm.stack)-sp < len(g.saved)+g.frame.code.maxStack+4 {
		return Undefined, false
	}
	return g.resumeNumbers(rt)
}

// resumeNumbers follows the next-resume path up to an ordinary yield.
// No call, allocation or exception is possible in the accepted prefix.
// The only store is deferred. Reads see it immediately, but the saved
// activation stays unchanged unless the entire step succeeds.
// Fused instructions retain the original operands and all subsequent
// opcodes, so each case below handles just the first scalar operation.
func (g *generator) resumeNumbers(rt *Runtime) (Value, bool) {
	code, pc := g.frame.code.code, int(g.frame.pc)
	if code[pc] != opResumeGen {
		return Undefined, false
	}
	pc = int(code[pc+1])
	if code[pc] != opPop {
		return Undefined, false
	}
	pc++
	var nums [4]float64
	var isBool [4]bool
	var truth [4]bool
	sp, base := 0, int(g.frame.lb)
	dst := -1
	var update float64
	for fuel := 24; fuel > 0; fuel-- {
		op := code[pc]
		switch op {
		case opGetLocal, opFLocalFold, opFLocalLocal, opFLocalInt, opFLocalArg,
			opFLocalLtLocalJumpF, opFLocalLeLocalJumpF, opFLocalIntLtJumpF,
			opFIncLocal, opFDecLocal, opGetArg, opFArgLocal, opFArgArg, opFArgInt:
			r := int(code[pc+1])
			if op != opGetArg && op != opFArgLocal && op != opFArgArg && op != opFArgInt {
				r += base
			}
			if sp >= len(nums) {
				return Undefined, false
			}
			if r == dst {
				nums[sp] = update
			} else {
				if g.saved[r].kind != KindNumber {
					return Undefined, false
				}
				nums[sp] = g.saved[r].num
			}
			isBool[sp] = false
			sp++
			pc += 2
		case opInt:
			if sp >= len(nums) {
				return Undefined, false
			}
			nums[sp] = float64(code[pc+1])
			isBool[sp] = false
			sp++
			pc += 2
		case opPutLocal, opFPutLocalGetLocal:
			if dst >= 0 || sp == 0 || isBool[sp-1] {
				return Undefined, false
			}
			dst = base + int(code[pc+1])
			sp--
			update = nums[sp]
			pc += 2
		case opInc, opDec:
			if sp == 0 || isBool[sp-1] {
				return Undefined, false
			}
			if op == opInc {
				nums[sp-1]++
			} else {
				nums[sp-1]--
			}
			pc++
		case opAdd, opSub, opMul, opLt, opLe, opGe, opGt, opFLtJumpF, opFLeJumpF, opFGeJumpF, opFGtJumpF:
			if sp < 2 || isBool[sp-2] || isBool[sp-1] {
				return Undefined, false
			}
			x, y := nums[sp-2], nums[sp-1]
			sp--
			switch op {
			case opAdd:
				nums[sp-1] = x + y
			case opSub:
				nums[sp-1] = x - y
			case opMul:
				nums[sp-1] = x * y
			case opLt, opFLtJumpF:
				isBool[sp-1] = true
				truth[sp-1] = x < y
			case opLe, opFLeJumpF:
				isBool[sp-1] = true
				truth[sp-1] = x <= y
			case opGt, opFGtJumpF:
				isBool[sp-1] = true
				truth[sp-1] = x > y
			case opGe, opFGeJumpF:
				isBool[sp-1] = true
				truth[sp-1] = x >= y
			}
			pc++
		case opJump:
			pc = int(code[pc+1])
		case opJumpIfFalse, opJumpIfTrue:
			if sp == 0 || !isBool[sp-1] {
				return Undefined, false
			}
			sp--
			if truth[sp] == (op == opJumpIfTrue) {
				pc = int(code[pc+1])
			} else {
				pc += 2
			}
		case opYield:
			if sp != 1 || rt.interruptFlag.Load() != 0 {
				return Undefined, false
			}
			if dst >= 0 {
				g.saved[dst] = Number(update)
			}
			g.frame.pc = int32(pc + 1)
			if isBool[0] {
				return Bool(truth[0]), true
			}
			return Number(nums[0]), true
		default:
			return Undefined, false
		}
	}
	return Undefined, false
}
