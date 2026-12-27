package js

// Recognize at least two left-associated Number operations and one
// final assignment. Later fusion cannot combine an operand load with
// a binary operator. The terminal store can be paired with another load.
func numberFold(c []int32) bool {
	for i := 2; i <= 35 && i+2 < len(c); i += 3 {
		switch c[i] {
		case opGetLocal, opGetArg, opInt, opConst:
		case opPutLocal:
			return i >= 8
		default:
			return false
		}
		if c[i+2] < opAdd || c[i+2] > opDiv {
			return false
		}
	}
	return false
}

// Evaluate with a single Number accumulator. Keep the old local until
// all operand checks have passed. On a miss execution can restart at the
// first load, including when a later operand will invoke user code.
func foldLocal(c []int32, locals, args, consts []Value) int {
	n := 0
next:
	for {
		v := locals[c[1]]
		if v.kind != KindNumber {
			return n
		}
		x := v.num
		for i := 2; ; i += 3 {
			var y float64
			r := c[i+1]
			switch c[i] {
			case opGetLocal:
				if locals[r].kind != KindNumber {
					return n
				}
				y = locals[r].num
			case opConst:
				if consts[r].kind != KindNumber {
					return n
				}
				y = consts[r].num
			case opGetArg:
				if args[r].kind != KindNumber {
					return n
				}
				y = args[r].num
			case opInt:
				y = float64(r)
			case opPutLocal, opFPutLocalGetLocal:
				if dst := &locals[r]; dst.kind == KindNumber {
					dst.num = x
				} else {
					*dst = Number(x)
				}
				n += i + 2
				c = c[i+2:]
				if len(c) == 0 || c[0] != opFLocalFold {
					return n
				}
				continue next
			default:
				return n
			}
			switch c[i+2] {
			case opAdd:
				x = float64(x + y)
			case opSub:
				x = float64(x - y)
			case opMul:
				x = float64(x * y)
			case opDiv:
				x = float64(x / y)
			default:
				return n
			}
		}
	}
}
