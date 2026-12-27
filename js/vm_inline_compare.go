package js

// Compare a small number of registers, fields and immediates directly.
// A short circuit can only reach the return or the following keep jump
// of the same kind. Thus a taken jump already determines the result.
func numericChain(fc *FuncCode, c []int32) bool {
	end := len(c)
	next := -1
	var jump int32
	for i := 0; i < 6; i++ {
		for j := 0; j < 2; j++ {
			if len(c) < 3 {
				return false
			}
			switch c[0] {
			case opInt:
				c = c[2:]
				continue
			case opFArgArg, opFArgInt, opGetArg, opFArgGetProp:
				if uint(c[1]) >= uint(fc.nparams) {
					return false
				}
				c = c[2:]
			case opFThisGetProp:
				c = c[1:]
			default:
				return false
			}
			if c[0] == opGetProp {
				if len(c) < 4 || uint32(c[2]) >= uint32(fc.nics) {
					return false
				}
				c = c[3:]
			}
		}
		if c[0] == opInt {
			if len(c) < 4 || c[2] != opAdd && c[2] != opSub {
				return false
			}
			c = c[3:]
		}
		switch c[0] {
		case opLt, opLe, opGt, opGe, opSeq, opSne:
		default:
			return false
		}
		c = c[1:]
		if len(c) == 0 {
			return i > 0 && next == end
		}
		if len(c) < 2 || c[0] != opJumpIfTrueKeep && c[0] != opJumpIfFalseKeep {
			return false
		}
		if i > 0 && (jump != c[0] || next != end && next != end-len(c)) {
			return false
		}
		jump, next = c[0], int(c[1])
		c = c[2:]
	}
	return false
}

func compareReturn(fc *FuncCode, this Value, args []Value) (Value, bool) {
	tail := fc.code
	for {
		var pair [2]float64
		for i := range pair {
			var v Value
			switch tail[0] {
			case opInt:
				pair[i] = float64(tail[1])
				tail = tail[2:]
				continue
			case opFThisGetProp:
				v = this
				tail = tail[1:]
			default:
				if uint(tail[1]) >= uint(len(args)) {
					return Value{}, false
				}
				v = args[tail[1]]
				tail = tail[2:]
			}
			if tail[0] == opGetProp {
				if v.kind != KindObject {
					return Value{}, false
				}
				o := v.obj()
				ic := &fc.ics[tail[2]]
				if o.flags&ofExotic != 0 || o.shape != ic.shape || o.shape.version != ic.version || ic.holder != nil {
					return Value{}, false
				}
				v = o.slots[ic.slot]
				tail = tail[3:]
			}
			if v.kind != KindNumber {
				return Value{}, false
			}
			pair[i] = v.num
		}
		x, y := pair[0], pair[1]
		if tail[0] == opInt {
			if tail[2] == opAdd {
				y += float64(tail[1])
			} else {
				y -= float64(tail[1])
			}
			tail = tail[3:]
		}
		var b bool
		switch tail[0] {
		case opLt:
			b = x < y
		case opLe:
			b = x <= y
		case opGt:
			b = x > y
		case opGe:
			b = x >= y
		case opSeq:
			b = x == y
		case opSne:
			b = x != y
		default:
			return Value{}, false
		}
		if tail[1] == opReturn || b == (tail[1] == opJumpIfTrueKeep) {
			return Bool(b), true
		}
		tail = tail[3:]
	}
}
