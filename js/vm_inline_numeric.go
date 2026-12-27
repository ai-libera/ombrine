package js

const (
	inlineNumericArgs uint8 = iota + 1
	inlineNumericInt
	inlineNumericConst
	inlineNumericEnvArg
	inlineNumericArgEnv
	inlineNumericChain
)

// The selector describes the immutable bytecode only. It can be shared by
// closures in different runtimes. A normal call remains available on any
// miss, without a second copy of the body or a mutable call-site cache.
func numericClosure(fc *FuncCode) uint8 {
	c := fc.code
	if len(c) < 8 || len(c) > 96 || !fc.simpleParams || fc.needsArgs || fc.nlocals != 0 {
		return inlineNone
	}
	end := len(c) - 3
	if c[end] != opReturn || c[end+1] != opUndef || c[end+2] != opReturn {
		return inlineNone
	}
	if end >= 12 && numericChain(fc, c[:end]) {
		return inlineNumericChain
	}
	if c[end-1] == opNot {
		end--
	}
	switch c[end-1] {
	case opAdd, opSub, opMul, opDiv, opMod, opBitAnd, opBitOr, opBitXor, opShl, opSar, opShr:
	default:
		return inlineNone
	}
	// Expect exactly two register operands followed by the operator.
	width := end - 1
	switch c[0] {
	case opFArgArg:
		if width == 4 && c[2] == opGetArg {
			return inlineNumericArgs
		}
	case opFArgInt:
		if width == 4 && c[2] == opInt {
			return inlineNumericInt
		}
	case opGetArg:
		if width == 4 && c[2] == opConst {
			return inlineNumericConst
		}
		if (c[2] == opGetEnv || c[2] == opGetEnvChk) && c[3] == 0 && width == opInfo[c[2]].n+3 {
			return inlineNumericArgEnv
		}
	case opGetEnv, opGetEnvChk:
		if c[1] == 0 && width == opInfo[c[0]].n+3 && c[width-2] == opGetArg {
			return inlineNumericEnvArg
		}
	}
	return inlineNone
}

// Interpret an entire numeric return using live argument and captured
// slots. Both operands must be primitive Numbers, so the operation has
// no user-visible intermediate effects or conversions.
func binaryReturn(fd *funcData, args []Value) (Value, bool) {
	code := fd.code
	c := code.code
	n := 4
	var x, y Value
	switch code.inlineOp {
	case inlineNumericEnvArg:
		n = opInfo[c[0]].n + 3
		if uint(c[n-1]) >= uint(len(args)) || fd.env == nil || uint(c[2]) >= uint(len(fd.env.slots)) {
			return Value{}, false
		}
		x, y = fd.env.slots[c[2]], args[c[n-1]]
	default:
		if uint(c[1]) >= uint(len(args)) {
			return Value{}, false
		}
		x = args[c[1]]
		switch code.inlineOp {
		case inlineNumericArgs:
			if uint(c[3]) >= uint(len(args)) {
				return Value{}, false
			}
			y = args[c[3]]
		case inlineNumericInt:
			y = Number(float64(c[3]))
		case inlineNumericConst:
			y = code.consts[c[3]]
		case inlineNumericArgEnv:
			n = opInfo[c[2]].n + 3
			if fd.env == nil || uint(c[4]) >= uint(len(fd.env.slots)) {
				return Value{}, false
			}
			y = fd.env.slots[c[4]]
		default:
			return Value{}, false
		}
	}
	if x.kind != KindNumber || y.kind != KindNumber {
		return Value{}, false
	}
	var z float64
	if c[n] == opAdd {
		z = x.num + y.num
	} else {
		z = numBinop(c[n], x.num, y.num)
	}
	if c[n+1] == opNot {
		return Bool(z == 0 || z != z), true
	}
	return Number(z), true
}

func inlineReturn(fd *funcData, this Value, args []Value) (Value, bool) {
	if fd.code.inlineOp == inlineNumericChain {
		return compareReturn(fd.code, this, args)
	}
	return binaryReturn(fd, args)
}
