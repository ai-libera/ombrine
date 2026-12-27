package js

import "strconv"

// Keep only flat results with independently allocated bytes. The two
// numbers and a slice of the result reconstruct the complete key.
type numberJoin struct {
	text         *jsString
	a, b         int32
	start, width uint8
}

type numberJoins [256]numberJoin

// At a Number + String, look for a second addition immediately after
// loading a non-observable stack slot. The intermediate cannot escape.
func (vm *vm) joinNumbers(a float64, sep *jsString) bool {
	f := &vm.frames[len(vm.frames)-1]
	c := f.code.code
	pc := int(f.pc)
	if pc+3 >= len(c) || c[pc+3] != opAdd {
		return false
	}
	var v Value
	switch c[pc+1] {
	case opGetArg:
		v = vm.stack[f.base+c[pc+2]]
	case opGetLocal:
		v = vm.stack[f.lb+c[pc+2]]
	case opInt:
		v = Int(int(c[pc+2]))
	default:
		return false
	}
	if v.kind != KindNumber {
		return false
	}
	result := vm.joinIntegers(a, sep, v.num)
	if result == nil {
		return false
	}
	vm.stack[vm.sp-2] = strVal(result)
	vm.sp--
	vm.stack[vm.sp] = Value{}
	f.pc += 4
	return true
}

func (vm *vm) joinIntegers(a float64, sep *jsString, b float64) *jsString {
	// This integer range always prints in fixed decimal. Both signs of
	// zero convert to 0. No user coercion is needed on this path.
	i, j := int32(a), int32(b)
	if float64(i) != a || float64(j) != b || sep.n > 24 || sep.left != nil || !sep.ascii {
		return nil
	}
	rt := vm.rt
	// Keep both ordinary concatenation charges even on a hit. Let the
	// original operations handle a memory check at either addition.
	charge := 2 * allocRope
	if vm.joins == nil {
		if vm.joinWarm < 32 {
			vm.joinWarm++
			return nil
		}
		charge += allocNumberJoins
	}
	if !rt.canChargeFast(charge) {
		return nil
	}
	rt.alloc(charge)
	if vm.joins == nil {
		vm.joins = new(numberJoins)
	}
	k := uint32(i)*0x9e3779b9 ^ uint32(j)*0x85ebca6b
	if sep.n > 0 {
		k ^= uint32(sep.s[0]) << 24
	}
	p := &vm.joins[k>>24]
	if s := p.text; s != nil && p.a == i && p.b == j && int(p.width) == sep.n && s.s[p.start:p.start+p.width] == sep.s {
		return s
	}

	var buf [11 + 24 + 11]byte
	out := strconv.AppendInt(buf[:0], int64(i), 10)
	start := len(out)
	out = append(out, sep.s...)
	out = strconv.AppendInt(out, int64(j), 10)
	result := newFlatStringKnown(string(out), len(out), true)
	*p = numberJoin{result, i, j, uint8(start), uint8(sep.n)}
	return result
}
