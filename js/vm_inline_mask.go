package js

// Read a bit field on this and test against either a captured constant
// property, a numeric argument or an immediate mask. On equality with a
// repeated mask, both loads are ordinary data reads with no intervening
// side effects.
func maskTest(fc *FuncCode) bool {
	c := fc.code
	if len(c) < 13 || len(c) > 24 || fc.isArrow || !fc.simpleParams || fc.needsArgs || fc.nlocals != 0 {
		return false
	}
	n := len(c) - 4
	if c[n+1] != opReturn || c[n+2] != opUndef || c[n+3] != opReturn || c[0] != opFThisGetProp || c[1] != opGetProp || uint(c[3]) >= uint(fc.nics) {
		return false
	}
	switch c[n] {
	case opEq, opNe, opSeq, opSne:
	default:
		return false
	}
	c = c[4:n]
	width := 2
	switch c[0] {
	case opInt, opGetArg:
	case opGetEnv, opGetEnvChk:
		if c[1] != 0 {
			return false
		}
		width = 1 + opInfo[c[0]].n
		if width < len(c) && c[width] == opGetProp {
			width += 3
			if width > len(c) || uint(c[width-1]) >= uint(fc.nics) {
				return false
			}
		}
	default:
		return false
	}
	if width+3 > len(c) || c[width] != opBitAnd {
		return false
	}
	rhs := c[width+1:]
	if len(rhs) == 2 && rhs[0] == opInt {
		return true
	}
	if len(rhs) != width {
		return false
	}
	// Site indices differ on a repeated data load.
	if width >= 6 {
		width--
	}
	for i := range width {
		if c[i] != rhs[i] {
			return false
		}
	}
	return true
}

func maskReturn(fd *funcData, base Value, args []Value) (Value, bool) {
	if base.kind != KindObject {
		return Undefined, false
	}
	fc := fd.code
	c := fc.code
	a, ok := icGet(base.obj(), &fc.ics[c[3]])
	if !ok || a.kind != KindNumber {
		return Undefined, false
	}
	width := 2
	var mask Value
	switch c[4] {
	case opInt:
		mask = Int(int(c[5]))
	case opGetArg:
		if uint(c[5]) >= uint(len(args)) {
			return Undefined, false
		}
		mask = args[c[5]]
	default:
		if fd.env == nil || uint(c[6]) >= uint(len(fd.env.slots)) {
			return Undefined, false
		}
		mask = fd.env.slots[c[6]]
		width = 1 + opInfo[c[4]].n
		if c[4+width] == opGetProp {
			if mask.kind != KindObject {
				return Undefined, false
			}
			mask, ok = icGet(mask.obj(), &fc.ics[c[6+width]])
			if !ok {
				return Undefined, false
			}
			width += 3
		}
	}
	if mask.kind != KindNumber {
		return Undefined, false
	}
	rhs := mask.num
	if c[5+width] == opInt {
		rhs = float64(c[6+width])
	}
	cmp := c[len(c)-4]
	eq := float64(toInt32(a.num)&toInt32(mask.num)) == rhs
	return Bool(eq == (cmp == opEq || cmp == opSeq)), true
}
