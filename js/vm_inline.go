package js

const (
	inlineNone  uint8 = 0
	inlineField uint8 = 128
	inlineIndex uint8 = 129
	inlineJoin  uint8 = 130
	inlineEmpty uint8 = 131
	inlineMask  uint8 = 132
)

// Only the immutable operation is common to runtimes. All receiver,
// argument, inline-cache and storage checks are performed at the call.
func inlineClosure(fc *FuncCode) uint8 {
	if maskTest(fc) {
		return inlineMask
	}

	if len(fc.code) == 2 && fc.code[0] == opUndef && fc.code[1] == opReturn && fc.simpleParams && !fc.needsArgs && fc.nlocals == 0 {
		return inlineEmpty
	}

	if op := numericClosure(fc); op != inlineNone {
		return op
	}
	c := fc.code
	end := len(c) - 3
	if end < 4 || end > 11 || fc.nlocals != 0 || !fc.simpleParams || fc.needsArgs || c[end] != opReturn || c[end+1] != opUndef || c[end+2] != opReturn {
		return inlineNone
	}
	if end == 8 && c[0] == opGetArg && c[2] == opConst && c[4] == opAdd && c[5] == opGetArg && c[7] == opAdd && uint(c[3]) < uint(len(fc.consts)) && fc.consts[c[3]].kind == KindString {
		return inlineJoin
	}
	if c[0] == opFThisGetProp || c[0] == opFArgGetProp {
		if c[0] == opFArgGetProp {
			c = c[1:]
			end--
		}
		if (end != 4 && end != 7) || c[1] != opGetProp || uint(c[2]) >= uint(len(fc.names)) || uint(c[3]) >= uint(fc.nics) {
			return inlineNone
		}
		if end == 4 || c[4] == opGetArg && c[6] == opGetElem || c[4] == opGetProp && uint(c[5]) < uint(len(fc.names)) && fc.names[c[5]] == wkey("length") {
			return inlineField
		}
	} else if c[0] == opThis && c[1] == opGetArg && c[3] == opGetElem {
		if end == 7 && c[4] == opGetArg && c[6] == opGetElem {
			return inlineIndex
		}
		if end == 11 && (c[4] == opFArgArg || c[4] == opGetArg) && c[6] == opGetArg && c[8] == opPutElem && c[9] == opPop && c[10] == opThis {
			return inlineIndex
		}
	}
	return inlineNone
}

func (vm *vm) quickResult(fd *funcData, this Value, args []Value, sp int) (Value, bool) {
	fc := fd.code
	if fc.ics == nil || sp+max(0, fc.nparams-len(args))+fc.maxStack > len(vm.stack) {
		return Undefined, false
	}
	if this.kind != KindObject && !fc.strict && !fc.isArrow {
		if !this.IsNullish() {
			return Undefined, false
		}
		this = vm.rt.global.Value()
	}
	if fc.inlineOp > inlineNone && fc.inlineOp < inlineField {
		return inlineReturn(fd, this, args)
	}
	switch fc.inlineOp {
	case inlineMask:
		return maskReturn(fd, this, args)
	case inlineEmpty:
		return Undefined, true
	case inlineField:
		return tryProjection(fc, this, args)
	case inlineIndex:
		return tryNested(vm.rt, fc.code, this, args)
	case inlineJoin:
		c := fc.code
		if uint(c[1]) < uint(len(args)) && uint(c[6]) < uint(len(args)) {
			a, b := args[c[1]], args[c[6]]
			if a.kind == KindNumber && b.kind == KindNumber {
				if s := vm.joinIntegers(a.num, fc.consts[c[3]].str(), b.num); s != nil {
					return strVal(s), true
				}
			}
		}
	}
	return Undefined, false
}

// Use only a live own-data IC populated by ordinary execution. The
// backing field and its elements are reloaded on every hit. No object
// or shape is retained by the leaf, and no getter runs on a miss.
func tryProjection(fc *FuncCode, base Value, args []Value) (Value, bool) {
	c := fc.code
	if c[0] == opFArgGetProp {
		if uint(c[1]) >= uint(len(args)) {
			return Value{}, false
		}
		base = args[c[1]]
		c = c[1:] // align the getprop operands with the this case
	}
	if base.kind != KindObject {
		return Value{}, false
	}
	o := base.obj()
	ic := &fc.ics[c[3]]
	if o.class != classObject || o.flags&ofExotic != 0 || ic.holder != nil || ic.shape != o.shape || ic.version != o.shape.version {
		return Value{}, false
	}
	v := o.slots[ic.slot]
	if c[4] == opReturn {
		return v, v.kind <= KindObject
	}
	if v.kind != KindObject || !arrayIterDense(v.obj()) {
		return Value{}, false
	}
	a := v.obj()
	if c[4] == opGetProp {
		return Number(float64(a.alen)), true
	}
	if uint(c[5]) >= uint(len(args)) || args[c[5]].kind != KindNumber {
		return Value{}, false
	}
	x := args[c[5]].num
	i := int(x)
	if uint(i) >= uint(a.alen) || float64(i) != x {
		return Value{}, false
	}
	v = a.elems[i]
	return v, v.kind <= KindObject
}

// Reload both arrays on every call. An own row may come from an Array
// subclass. Only a hole fill needs the standard prototype checks.
func tryNested(rt *Runtime, c []int32, base Value, args []Value) (Value, bool) {
	if base.kind != KindObject || uint(c[2]) >= uint(len(args)) || uint(c[5]) >= uint(len(args)) {
		return Value{}, false
	}
	outer, x, y := base.obj(), args[c[2]], args[c[5]]
	if x.kind != KindNumber || y.kind != KindNumber || !arrayIterDense(outer) {
		return Value{}, false
	}
	i := int(x.num)
	if uint(i) >= uint(outer.alen) || float64(i) != x.num || outer.elems[i].kind != KindObject {
		return Value{}, false
	}
	row, j := outer.elems[i].obj(), int(y.num)
	if float64(j) != y.num {
		return Value{}, false
	}
	if !arrayIterDense(row) {
		// Share the bridge's checked scalar operations. fastPut can also
		// accept an ignored out-of-bounds store, so check the index here.
		ta := fixedPrivateView(row)
		if ta == nil || uint(j) >= uint(ta.fixedLen) || uint64(ta.fixedLen) >= 1<<32 {
			return Value{}, false
		}
		if c[6] == opGetElem {
			return ta.fastGet(j)
		}
		if uint(c[7]) >= uint(len(args)) || args[c[7]].kind != KindNumber || !ta.fastPut(j, args[c[7]].num) {
			return Value{}, false
		}
		return base, true
	}
	if uint(j) >= uint(row.alen) {
		return Value{}, false
	}
	v := row.elems[j]
	if c[6] == opGetElem {
		return v, v.kind <= KindObject
	}
	if uint(c[7]) >= uint(len(args)) || args[c[7]].kind > KindObject {
		return Value{}, false
	}
	if v.kind > KindObject && (v.kind != kindEmpty || row.proto != rt.arrayProto || !rt.noIndexedProto ||
		row.flags&(ofNoElems|ofNonExtensible|ofProtoWatched) != 0 || row.shape.idxKeys != 0 || j >= maxDenseElems) {
		return Value{}, false
	}
	// No length change or allocation. All guards precede the sole write,
	// even when outer and row are the same object.
	row.elems[j] = args[c[7]]
	return base, true
}

// Only fixed-size private views whose backing store cannot change under
// us. Shared, host-backed and resizable buffers stay in the interpreter.
func fixedPrivateView(o *Object) *typedArray {
	if o.class != classTypedArray {
		return nil
	}
	ta, ok := o.internal.(*typedArray)
	if !ok || ta.tracking || ta.isBig() {
		return nil
	}
	ab := ta.ab
	if ab.shared || ab.sm != nil || ab.detached || ab.hostOwned || ab.resizable || ta.outOfBounds() {
		return nil
	}
	return ta
}

func arrayIterDense(o *Object) bool {
	return o.class == classArray && o.ex == nil && o.flags&ofExotic == 0 && uint64(o.alen) <= uint64(len(o.elems))
}
