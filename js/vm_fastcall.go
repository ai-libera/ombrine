package js

import (
	"encoding/binary"
	"math"
	"strings"

	"browser/js/internal/jsmath"
)

// Fast natives: builtins that opCall runs without the native call glue
// (Runtime.call, enterCall, the host-forwarding check, the in-native
// memory bookkeeping). funcData.fast names the builtin; markFastNatives
// sets it on this realm's function objects after initialisation, so a
// script that replaces a method (Math.floor = ...) gets an unmarked
// function. Each fast case handles only arguments it can complete
// without calling user code, triggering a heap walk or throwing, and otherwise
// leaves the call to the generic path.
//
// Function.prototype.call and .apply of a plain closure push the
// target's frame inline like a direct call, instead of re-entering the
// interpreter through callClosure (a nested run1 per call).
const (
	fastNone uint8 = iota
	fastFnCall
	fastFnApply
	fastCharCodeAt
	fastImul
	fastMapGet
	fastMapHas
	fastMapSet
	fastMapDelete
	fastSetHas
	fastSetAdd
	fastSetDelete
	fastFloor
	fastAbs
	fastMathMin
	fastMathMax
	fastMathSqrt
	fastMathCeil
	fastMathRound
	fastMathSin
	fastMathCos
	fastMathPow
	fastMathAtan2
	fastMathHypot
	fastStrCharAt
	fastStrIndexOf
	fastStrSlice
	fastStrFromCharCode
	fastArrayPush
	fastArrayPop
	fastHasOwn
	fastStrLocaleCompare
	// Date fast natives are dispatched out-of-line in fastDateExec so
	// fastNativeExec's hot switch stays small for L1i locality.
	fastDateGetTime
	fastDateSetTime
	fastDateGetFullYear
	fastDateGetMonth
	fastDateGetDate
	fastDateGetDay
	fastDateGetHours
	fastDateGetMinutes
	fastDateGetSeconds
	fastDateGetMilliseconds
	fastDateGetTimezoneOffset
	fastDateGetYear
	fastDateGetUTCFullYear
	fastDateGetUTCMonth
	fastDateGetUTCDate
	fastDateGetUTCDay
	fastDateGetUTCHours
	fastDateGetUTCMinutes
	fastDateGetUTCSeconds
	fastDateGetUTCMilliseconds
)

// maxFastApplyArgs bounds the argument list fastFnApply and fastBoundCall
// spread onto the stack; longer lists take the generic path.
const maxFastApplyArgs = 256

func (rt *Runtime) markFastNatives() {
	mark := func(o *Object, name string, id uint8) {
		if o == nil {
			return
		}
		if s := o.shape.lookup(wkey(name)); s >= 0 {
			if m, ok := o.slots[s].payload().(*lazyBuiltin); ok {
				m.fast = id
				return
			}
			if o.shape.props[s].flags&pAccessor != 0 {
				return
			}
			if v := o.slots[s]; v.kind == KindObject {
				if fd := v.obj().fn; fd != nil && fd.kind == fkNative {
					fd.fast = id
				}
			}
		}
	}
	mark(rt.functionProto, "call", fastFnCall)
	mark(rt.functionProto, "apply", fastFnApply)
	mark(rt.stringProto, "charCodeAt", fastCharCodeAt)
	mark(rt.stringProto, "charAt", fastStrCharAt)
	mark(rt.stringProto, "indexOf", fastStrIndexOf)
	mark(rt.stringProto, "slice", fastStrSlice)
	mark(rt.stringProto, "localeCompare", fastStrLocaleCompare)
	mark(rt.stringCtor, "fromCharCode", fastStrFromCharCode)
	mark(rt.mapProto, "get", fastMapGet)
	mark(rt.mapProto, "has", fastMapHas)
	mark(rt.mapProto, "set", fastMapSet)
	mark(rt.mapProto, "delete", fastMapDelete)
	mark(rt.setProto, "has", fastSetHas)
	mark(rt.setProto, "add", fastSetAdd)
	mark(rt.setProto, "delete", fastSetDelete)
	mark(rt.dateProto, "getTime", fastDateGetTime)
	mark(rt.dateProto, "valueOf", fastDateGetTime)
	mark(rt.dateProto, "setTime", fastDateSetTime)
	mark(rt.dateProto, "getFullYear", fastDateGetFullYear)
	mark(rt.dateProto, "getMonth", fastDateGetMonth)
	mark(rt.dateProto, "getDate", fastDateGetDate)
	mark(rt.dateProto, "getDay", fastDateGetDay)
	mark(rt.dateProto, "getHours", fastDateGetHours)
	mark(rt.dateProto, "getMinutes", fastDateGetMinutes)
	mark(rt.dateProto, "getSeconds", fastDateGetSeconds)
	mark(rt.dateProto, "getMilliseconds", fastDateGetMilliseconds)
	mark(rt.dateProto, "getTimezoneOffset", fastDateGetTimezoneOffset)
	mark(rt.dateProto, "getYear", fastDateGetYear)
	mark(rt.dateProto, "getUTCFullYear", fastDateGetUTCFullYear)
	mark(rt.dateProto, "getUTCMonth", fastDateGetUTCMonth)
	mark(rt.dateProto, "getUTCDate", fastDateGetUTCDate)
	mark(rt.dateProto, "getUTCDay", fastDateGetUTCDay)
	mark(rt.dateProto, "getUTCHours", fastDateGetUTCHours)
	mark(rt.dateProto, "getUTCMinutes", fastDateGetUTCMinutes)
	mark(rt.dateProto, "getUTCSeconds", fastDateGetUTCSeconds)
	mark(rt.dateProto, "getUTCMilliseconds", fastDateGetUTCMilliseconds)
	mark(rt.arrayProto, "push", fastArrayPush)
	mark(rt.arrayProto, "pop", fastArrayPop)
	mark(rt.objectProto, "hasOwnProperty", fastHasOwn)
	if g := rt.global; g != nil {
		if s := g.shape.lookup(wkey("Math")); s >= 0 && g.shape.props[s].flags&pAccessor == 0 {
			if v := g.slots[s]; v.kind == KindObject {
				m := v.obj()
				mark(m, "imul", fastImul)
				mark(m, "floor", fastFloor)
				mark(m, "abs", fastAbs)
				mark(m, "min", fastMathMin)
				mark(m, "max", fastMathMax)
				mark(m, "sqrt", fastMathSqrt)
				mark(m, "ceil", fastMathCeil)
				mark(m, "round", fastMathRound)
				mark(m, "sin", fastMathSin)
				mark(m, "cos", fastMathCos)
				mark(m, "pow", fastMathPow)
				mark(m, "atan2", fastMathAtan2)
				mark(m, "hypot", fastMathHypot)
			}
		}
	}
}

// Host receivers can forward even otherwise pure native calls. Check the
// receiver of each intrinsic as well as that of the final method.
func nativeHostReceiver(v Value) bool {
	if v.kind != KindObject {
		return false
	}
	_, host := v.obj().ex.(*hostExotic)
	return host
}

// fastNativeExec runs a leaf fast native (id > fastFnApply) directly on
// (this, args) without touching the VM stack. It reports whether it handled
// the call without invoking user code, triggering a heap walk or throwing.
func (vm *vm) fastNativeExec(id uint8, this Value, args []Value) (Value, bool) {
	if id >= fastDateGetTime {
		return vm.fastDateExec(id, this, args)
	}
	argc := len(args)
	switch id {
	case fastCharCodeAt:
		if this.kind != KindString {
			return Value{}, false
		}
		p := 0.0
		if argc > 0 {
			a := args[0]
			if a.kind != KindNumber {
				return Value{}, false
			}
			if p = a.num; p != p {
				p = 0
			}
		}
		s := this.str()
		if p = math.Trunc(p); p < 0 || p >= float64(s.n) {
			return valNaN, true
		}
		return Value{kind: KindNumber, num: float64(s.At(int(p)))}, true
	case fastImul:
		if argc < 2 || args[0].kind != KindNumber || args[1].kind != KindNumber {
			return Value{}, false
		}
		return Value{kind: KindNumber, num: float64(toInt32(args[0].num) * toInt32(args[1].num))}, true
	case fastFloor, fastAbs, fastMathMin, fastMathMax, fastMathSqrt, fastMathCeil, fastMathRound, fastMathSin, fastMathCos:
		return simpleMath(id, args)
	case fastStrLocaleCompare:
		// Leave initialization, coercion and explicit options to the builtin.
		// Flat ASCII is already valid UTF-8. Keep the exact runtime collator.
		// fastNativeExec also serves a bound Function.prototype.call.
		// Reserve the bound call, call itself and the target native.
		rt := vm.rt
		if argc != 1 || this.kind != KindString || args[0].kind != KindString || rt.defaultCollator == nil ||
			rt.callDepth+3 > rt.maxCallDepth || rt.interruptFlag.Load() != 0 {
			return Value{}, false
		}
		a, b := this.str(), args[0].str()
		if !a.ascii || !b.ascii || a.left != nil || b.left != nil || a.n > 64 || b.n > 64 {
			return Value{}, false
		}
		return Int(rt.compareWith(rt.defaultCollator, a.s, b.s)), true
	case fastStrCharAt:
		if this.kind != KindString {
			return Value{}, false
		}
		p := 0.0
		if argc > 0 {
			a := args[0]
			if a.kind != KindNumber {
				return Value{}, false
			}
			if p = a.num; p != p {
				p = 0
			}
		}
		s := this.str()
		if p = math.Trunc(p); p < 0 || p >= float64(s.n) {
			return strVal(emptyString), true
		}
		return strVal(unitString(s.At(int(p)))), true
	case fastStrIndexOf:
		if this.kind != KindString || argc < 1 || args[0].kind != KindString {
			return Value{}, false
		}
		s, sub := this.str(), args[0].str()
		if !s.ascii || s.left != nil || !sub.ascii || sub.left != nil {
			return Value{}, false
		}
		pos := 0
		if argc >= 2 && args[1].kind != KindUndefined {
			if args[1].kind != KindNumber {
				return Value{}, false
			}
			f := toIntegerOrInfinity(args[1].num)
			if f <= 0 {
				pos = 0
			} else if f >= float64(s.n) {
				pos = s.n
			} else {
				pos = int(f)
			}
		}
		if sub.n == 0 {
			return Int(pos), true
		}
		if pos+sub.n > s.n {
			return Int(-1), true
		}
		i := strings.Index(s.s[pos:], sub.s)
		if i < 0 {
			return Int(-1), true
		}
		return Int(i + pos), true
	case fastStrSlice:
		if this.kind != KindString {
			return Value{}, false
		}
		s := this.str()
		if !s.ascii || s.left != nil {
			return Value{}, false
		}
		n := int64(s.n)
		from := int64(0)
		if argc >= 1 && args[0].kind != KindUndefined {
			if args[0].kind != KindNumber {
				return Value{}, false
			}
			from = relIndex(toIntegerOrInfinity(args[0].num), n)
		}
		to := n
		if argc >= 2 && args[1].kind != KindUndefined {
			if args[1].kind != KindNumber {
				return Value{}, false
			}
			to = relIndex(toIntegerOrInfinity(args[1].num), n)
		}
		if from >= to {
			return strVal(emptyString), true
		}
		return strVal(s.Substring(int(from), int(to))), true
	case fastStrFromCharCode:
		if argc != 1 || args[0].kind != KindNumber {
			return Value{}, false
		}
		return strVal(unitString(toUint16f(args[0].num))), true
	case fastMapGet, fastMapHas:
		if this.kind != KindObject || argc < 1 {
			return Value{}, false
		}
		o := this.obj()
		if o.class != classMap {
			return Value{}, false
		}
		m, ok := o.internal.(*orderedMap)
		if !ok {
			return Value{}, false
		}
		if id == fastMapHas {
			return Bool(m.has(args[0])), true
		}
		v, _ := m.get(args[0])
		return v, true
	case fastMapSet:
		if this.kind != KindObject {
			return Value{}, false
		}
		o := this.obj()
		if o.class != classMap {
			return Value{}, false
		}
		m, ok := o.internal.(*orderedMap)
		if !ok {
			return Value{}, false
		}
		var k, v Value
		if argc > 0 {
			k = args[0]
			if argc > 1 {
				v = args[1]
			}
		}
		if handled, _ := m.setNoGrow(k, v); !handled {
			return Value{}, false
		}
		return this, true
	case fastMapDelete:
		if this.kind != KindObject {
			return Value{}, false
		}
		o := this.obj()
		if o.class != classMap {
			return Value{}, false
		}
		m, ok := o.internal.(*orderedMap)
		if !ok {
			return Value{}, false
		}
		var k Value
		if argc > 0 {
			k = args[0]
		}
		return Bool(m.delete(k)), true
	case fastSetHas:
		if this.kind != KindObject {
			return Value{}, false
		}
		o := this.obj()
		if o.class != classSet {
			return Value{}, false
		}
		m, ok := o.internal.(*orderedMap)
		if !ok {
			return Value{}, false
		}
		var k Value
		if argc > 0 {
			k = args[0]
		}
		return Bool(m.has(k)), true
	case fastSetAdd:
		if this.kind != KindObject {
			return Value{}, false
		}
		o := this.obj()
		if o.class != classSet {
			return Value{}, false
		}
		m, ok := o.internal.(*orderedMap)
		if !ok {
			return Value{}, false
		}
		var k Value
		if argc > 0 {
			k = args[0]
		}
		if handled, _ := m.setNoGrow(k, Undefined); !handled {
			return Value{}, false
		}
		return this, true
	case fastSetDelete:
		if this.kind != KindObject {
			return Value{}, false
		}
		o := this.obj()
		if o.class != classSet {
			return Value{}, false
		}
		m, ok := o.internal.(*orderedMap)
		if !ok {
			return Value{}, false
		}
		var k Value
		if argc > 0 {
			k = args[0]
		}
		return Bool(m.delete(k)), true
	case fastArrayPush:
		if this.kind != KindObject || argc > 32 {
			return Value{}, false
		}
		o := this.obj()
		if argc != 1 || len(o.elems) >= cap(o.elems) {
			return vm.appendPacked(o, args, 0)
		}
		if !fastArray(o) || len(o.elems)+1 >= maxDenseElems || (!(o.proto == vm.rt.arrayProto && vm.rt.noIndexedProto) && vm.protoHasIndexed(o)) {
			return Value{}, false
		}
		n := len(o.elems)
		o.elems = o.elems[:n+1]
		o.elems[n] = args[0]
		o.alen++
		return Value{kind: KindNumber, num: float64(o.alen)}, true
	case fastArrayPop:
		if this.kind != KindObject {
			return Value{}, false
		}
		o := this.obj()
		if !fastArray(o) {
			return Value{}, false
		}
		n := len(o.elems)
		if n == 0 {
			return Undefined, true
		}
		v := o.elems[n-1]
		if v.kind == kindEmpty {
			return Value{}, false
		}
		o.elems[n-1] = Value{}
		o.elems = o.elems[:n-1]
		o.alen--
		return v, true
	case fastHasOwn:
		if this.kind != KindObject || argc < 1 || args[0].kind != KindString {
			return Value{}, false
		}
		o := this.obj()
		ks := args[0].str()
		if o.flags&ofExotic != 0 || ks.left != nil || maybeIndex(ks.s) || (o.class == classArray && ks.s == "length") {
			return Value{}, false
		}
		return Bool(o.shape.lookup(PropertyKey{name: ks.s}) >= 0), true
	}
	return Value{}, false
}

// fastDateExec handles Date.prototype fast natives out of line so
// fastNativeExec's hot switch stays small.
//
//go:noinline
func (vm *vm) fastDateExec(id uint8, this Value, args []Value) (Value, bool) {
	if this.kind != KindObject {
		return Value{}, false
	}
	o := this.obj()
	if o.class != classDate || o.x == nil || o.x.primitive.kind != KindNumber {
		return Value{}, false
	}
	if id == fastDateGetTime {
		return o.x.primitive, true
	}
	if id == fastDateSetTime {
		if len(args) < 1 || args[0].kind != KindNumber {
			return Value{}, false
		}
		v := Number(timeClip(args[0].num))
		o.x.primitive = v
		return v, true
	}
	tv := o.x.primitive.num
	if tv != tv {
		return valNaN, true
	}
	if id <= fastDateGetYear {
		f, off := vm.rt.dateLocalFields(o, tv)
		switch id {
		case fastDateGetFullYear:
			return Value{kind: KindNumber, num: float64(f.year)}, true
		case fastDateGetMonth:
			return Value{kind: KindNumber, num: float64(f.month)}, true
		case fastDateGetDate:
			return Value{kind: KindNumber, num: float64(f.day)}, true
		case fastDateGetDay:
			return Value{kind: KindNumber, num: float64(f.wday)}, true
		case fastDateGetHours:
			return Value{kind: KindNumber, num: float64(f.hour)}, true
		case fastDateGetMinutes:
			return Value{kind: KindNumber, num: float64(f.min)}, true
		case fastDateGetSeconds:
			return Value{kind: KindNumber, num: float64(f.sec)}, true
		case fastDateGetMilliseconds:
			return Value{kind: KindNumber, num: float64(f.ms)}, true
		case fastDateGetTimezoneOffset:
			if off == 0 {
				return valZero, true
			}
			return Value{kind: KindNumber, num: -off / msPerMinute}, true
		default:
			return Value{kind: KindNumber, num: float64(f.year - 1900)}, true
		}
	}
	f := dateUTCFields(o, tv)
	switch id {
	case fastDateGetUTCFullYear:
		return Value{kind: KindNumber, num: float64(f.year)}, true
	case fastDateGetUTCMonth:
		return Value{kind: KindNumber, num: float64(f.month)}, true
	case fastDateGetUTCDate:
		return Value{kind: KindNumber, num: float64(f.day)}, true
	case fastDateGetUTCDay:
		return Value{kind: KindNumber, num: float64(f.wday)}, true
	case fastDateGetUTCHours:
		return Value{kind: KindNumber, num: float64(f.hour)}, true
	case fastDateGetUTCMinutes:
		return Value{kind: KindNumber, num: float64(f.min)}, true
	case fastDateGetUTCSeconds:
		return Value{kind: KindNumber, num: float64(f.sec)}, true
	default:
		return Value{kind: KindNumber, num: float64(f.ms)}, true
	}
}

// fastCall runs the call at f.pc (opCall with argc arguments, callee at
// vm.stack[fnIdx]) of the fast native id (or bound function when id == 0),
// with vm.sp and f.pc current. It reports whether it completed the
// instruction (result stored, or the target's frame pushed); err is an
// exception thrown by the instruction. When it reports false nothing has
// changed.
func (vm *vm) fastCall(f *frame, id uint8, fnIdx, argc int) (bool, error) {
	rt := vm.rt
	stack := vm.stack
	this := stack[fnIdx+1]
	args := stack[fnIdx+2 : vm.sp]
	// These paths can elide up to three entries (a bound function,
	// Function.prototype.call and its target). Near the depth limit
	// use the ordinary call for its precise charges and exception.
	if rt.callDepth+3 > rt.maxCallDepth || rt.interruptFlag.Load() != 0 {
		return false, nil
	}
	if id == fastNone {
		return vm.fastBoundCall(f, stack[fnIdx].obj().fn.bound, fnIdx, argc)
	}
	if nativeHostReceiver(this) {
		return false, nil
	}
	if id > fastFnApply {
		v, ok := vm.fastNativeExec(id, this, args)
		if !ok {
			return false, nil
		}
		clear(stack[fnIdx+1 : vm.sp])
		stack[fnIdx] = v
		vm.sp = fnIdx + 1
		f.pc += 2
		return true, nil
	}
	switch id {
	case fastFnCall, fastFnApply:
		if this.kind != KindObject {
			return false, nil
		}
		fo := this.obj()
		fd := fo.fn
		if fd == nil {
			return false, nil
		}
		// Function.prototype.call on a leaf fast native (e.g. charCodeAt.call(s, i),
		// push.call(a, v), pop.call(a), Map.prototype.get.call(m, k)): run directly
		// without shifting the stack or going through rt.call twice.
		if id == fastFnCall && fd.kind == fkNative && fd.fast > fastFnApply {
			recv := Undefined
			var nargs []Value
			if argc > 0 {
				recv = args[0]
				nargs = args[1:]
			}
			if nativeHostReceiver(recv) {
				return false, nil
			}
			v, ok := vm.fastNativeExec(fd.fast, recv, nargs)
			if !ok {
				return false, nil
			}
			clear(stack[fnIdx+1 : vm.sp])
			stack[fnIdx] = v
			vm.sp = fnIdx + 1
			f.pc += 2
			return true, nil
		}
		if !fd.plain || fd.kind != fkClosure || rt.callDepth >= rt.maxCallDepth || rt.interruptFlag.Load() != 0 {
			return false, nil
		}
		if id == fastFnCall {
			// [call, fn, thisArg, a...] -> [fn, thisArg, a...]
			stack[fnIdx] = this
			if argc == 0 {
				stack[fnIdx+1] = Undefined
			} else {
				copy(stack[fnIdx+1:], stack[fnIdx+2:vm.sp])
				vm.sp--
				stack[vm.sp] = Value{}
				argc--
			}
		} else {
			if argc > 2 {
				return false, nil
			}
			var list []Value
			var ax *argsExotic
			if argc == 2 {
				lv := args[1]
				if lv.kind == KindObject {
					o := lv.obj()
					var ok bool
					if ax, ok = applyListFast(o); !ok {
						return false, nil
					}
					list = o.elems
				} else if lv.kind != KindUndefined && lv.kind != KindNull {
					return false, nil // TypeError: generic path
				}
			}
			// [apply, fn, thisArg, list] -> [fn, thisArg, list...]
			ta := Undefined
			if argc >= 1 {
				ta = args[0]
			}
			if n := fnIdx + 2 + len(list); n > len(stack) {
				if err := vm.ensure(n); err != nil {
					return false, nil
				}
				stack = vm.stack
			}
			clear(stack[fnIdx+2 : vm.sp])
			stack[fnIdx] = this
			stack[fnIdx+1] = ta
			copy(stack[fnIdx+2:], list)
			if ax != nil {
				// mapped arguments: the parameters hold the values
				for i, s := range ax.mapped[:min(len(ax.mapped), len(list))] {
					if s >= 0 {
						stack[fnIdx+2+i] = ax.env.slots[s]
					}
				}
			}
			argc = len(list)
			vm.sp = fnIdx + 2 + argc
		}
		return vm.pushAppliedClosure(f, fo, fnIdx, argc)
	}
	return false, nil
}

func (vm *vm) pushAppliedClosure(f *frame, fo *Object, fnIdx, argc int) (bool, error) {
	rt := vm.rt
	// inline JS-to-JS call, as opCall does for a plain closure
	rt.callDepth++
	f.pc += 2
	nf := vm.pushFrame()
	if err := vm.setupFrame(nf, fo, fo.fn.code, fnIdx+2, argc, vm.stack[fnIdx+1], Undefined); err != nil {
		// the stack was rearranged: throw at the call
		rt.callDepth--
		vm.popFrame()
		vm.frames[len(vm.frames)-1].pc -= 2
		return true, err
	}
	nf.ret = int32(fnIdx)
	nf.entry = false
	nf.construct = false
	return true, nil
}

// forwardArguments recognizes a complete zero-parameter wrapper whose
// arguments binding is local and used exactly once, in
// this.method.apply(this, arguments). Leave the wrapper on the stack:
// legacy caller and arguments accessors can still inspect its actuals.
func (vm *vm) forwardArguments(f *frame) (bool, error) {
	fc, rt := f.code, vm.rt
	c := fc.code
	if len(c) != 18 || f.pc != 0 || f.argsObj != nil || f.gen != nil ||
		fc.nparams != 0 || !fc.simpleParams || len(fc.argMap) != 0 || fc.nlocals != 1 || f.this.kind != KindObject ||
		c[0] != opArguments || c[1] != opPutLocal || c[2] != 0 ||
		c[3] != opFThisGetProp || c[4] != opGetProp || c[7] != opGetMethod ||
		c[10] != opThis || c[11] != opGetLocal || c[12] != 0 ||
		c[13] != opCall || c[14] != 2 || c[15] != opPop || c[16] != opUndef || c[17] != opReturn {
		return false, nil
	}
	base, argc, at := int(f.base), int(f.argc), vm.sp
	if base < 0 || argc < 0 || argc > maxFastApplyArgs || base+argc != int(f.lb) ||
		at != int(f.lb)+1 || at+2+argc > len(vm.stack) || rt.callDepth >= rt.maxCallDepth ||
		rt.mem.alloc > rt.mem.trigger-allocObject {
		return false, nil
	}
	// Re-read both data properties without invoking getters or hooks. A
	// custom apply can observe the arguments object, so it must miss.
	target, found, _ := f.this.obj().LookupDataNoSide(fc.names[c[5]])
	if !found || target.kind != KindObject || nativeHostReceiver(target) {
		return false, nil
	}
	fo := target.obj()
	if fd := fo.fn; fd == nil || !fd.plain || fd.kind != fkClosure || fo.flags&ofCallable == 0 {
		return false, nil
	}
	apply, found, _ := fo.LookupDataNoSide(fc.names[c[8]])
	if !found || apply.kind != KindObject {
		return false, nil
	}
	if fd := apply.obj().fn; fd == nil || fd.kind != fkNative || fd.fast != fastFnApply || apply.obj().flags&ofCallable == 0 {
		return false, nil
	}
	args := vm.stack[base : base+argc]
	for _, arg := range args {
		if arg.kind == kindEmpty {
			return false, nil
		}
	}
	if rt.interruptFlag.Load() != 0 {
		return false, nil
	}
	// Keep the normal allocation charge without crossing a collection
	// threshold. Only the unused wrapper local remains undefined.
	rt.alloc(allocObject)
	vm.stack[at], vm.stack[at+1] = target, f.this
	copy(vm.stack[at+2:], args)
	vm.sp = at + 2 + argc
	f.pc = 13
	return vm.pushAppliedClosure(f, fo, at, argc)
}

// fastBoundCall handles calling a bound function directly on the VM stack
// (zero heap allocation for the combined argument list): either unwrapping
// Function.prototype.call.bind(target) to a fast native or plain closure,
// or invoking a bound plain closure / leaf fast native inline.
func (vm *vm) fastBoundCall(f *frame, b *boundFunc, fnIdx, argc int) (bool, error) {
	if b == nil || b.target == nil || b.target.fn == nil {
		return false, nil
	}
	if nativeHostReceiver(b.this) {
		return false, nil
	}
	rt := vm.rt
	stack := vm.stack
	t := b.target
	td := t.fn
	// Function.prototype.call.bind(target) with no extra bound args:
	// the first call argument is target's `this`, the rest are target's args.
	if td.kind == fkNative && td.fast == fastFnCall && len(b.args) == 0 {
		if b.this.kind != KindObject {
			return false, nil
		}
		fo := b.this.obj()
		fd := fo.fn
		if fd == nil {
			return false, nil
		}
		if fd.kind == fkNative && fd.fast > fastFnApply {
			recv := Undefined
			var nargs []Value
			if argc > 0 {
				recv = stack[fnIdx+2]
				nargs = stack[fnIdx+3 : vm.sp]
			}
			if nativeHostReceiver(recv) {
				return false, nil
			}
			v, ok := vm.fastNativeExec(fd.fast, recv, nargs)
			if !ok {
				return false, nil
			}
			clear(stack[fnIdx+1 : vm.sp])
			stack[fnIdx] = v
			vm.sp = fnIdx + 1
			f.pc += 2
			return true, nil
		}
		if fd.kind == fkClosure && fd.plain && rt.callDepth < rt.maxCallDepth && rt.interruptFlag.Load() == 0 {
			stack[fnIdx] = b.this
			if argc == 0 {
				stack[fnIdx+1] = Undefined
			} else {
				copy(stack[fnIdx+1:], stack[fnIdx+2:vm.sp])
				vm.sp--
				stack[vm.sp] = Value{}
				argc--
			}
			rt.callDepth++
			f.pc += 2
			nf := vm.pushFrame()
			if err := vm.setupFrame(nf, fo, fd.code, fnIdx+2, argc, stack[fnIdx+1], Undefined); err != nil {
				rt.callDepth--
				vm.popFrame()
				vm.frames[len(vm.frames)-1].pc -= 2
				return true, err
			}
			nf.ret = int32(fnIdx)
			nf.entry = false
			nf.construct = false
			return true, nil
		}
		return false, nil
	}
	// Bound leaf fast native with no bound args (e.g. charCodeAt.bind(str)).
	if td.kind == fkNative && td.fast > fastFnApply && len(b.args) == 0 {
		v, ok := vm.fastNativeExec(td.fast, b.this, stack[fnIdx+2:vm.sp])
		if !ok {
			return false, nil
		}
		clear(stack[fnIdx+1 : vm.sp])
		stack[fnIdx] = v
		vm.sp = fnIdx + 1
		f.pc += 2
		return true, nil
	}
	// Bound plain JS closure: prepend b.args in-place on the VM stack.
	if td.kind == fkClosure && td.plain && rt.callDepth < rt.maxCallDepth && rt.interruptFlag.Load() == 0 {
		nb := len(b.args)
		total := nb + argc
		if total > maxFastApplyArgs {
			return false, nil
		}
		if need := fnIdx + 2 + total; need > len(stack) {
			if err := vm.ensure(need); err != nil {
				return false, nil
			}
			stack = vm.stack
		}
		stack[fnIdx] = objVal(t)
		stack[fnIdx+1] = b.this
		if nb > 0 {
			copy(stack[fnIdx+2+nb:fnIdx+2+total], stack[fnIdx+2:fnIdx+2+argc])
			copy(stack[fnIdx+2:fnIdx+2+nb], b.args)
		}
		vm.sp = fnIdx + 2 + total
		rt.callDepth++
		f.pc += 2
		nf := vm.pushFrame()
		if err := vm.setupFrame(nf, t, td.code, fnIdx+2, total, b.this, Undefined); err != nil {
			rt.callDepth--
			vm.popFrame()
			vm.frames[len(vm.frames)-1].pc -= 2
			return true, err
		}
		nf.ret = int32(fnIdx)
		nf.entry = false
		nf.construct = false
		return true, nil
	}
	return false, nil
}

// callPackedSpread consumes opPackSpread and its following opCallSpread.
// A short, ordinary dense array with the original iterator contributes
// exactly its current elements. Snapshot them before calling any JS.
// An intrinsic push with a guarded receiver can consume the slice directly.
func (vm *vm) callPackedSpread(n, callPC int) (bool, error) {
	var args [8]Value
	at := vm.sp - n - 3
	target, tail := vm.stack[at], vm.stack[vm.sp-1]
	if target.kind != KindObject || tail.kind != KindObject {
		return false, nil
	}
	fo, src := target.obj(), tail.obj()
	if fd := fo.fn; fd != nil && fd.kind == fkNative && fd.fast == fastArrayPush && fo.flags&ofCallable != 0 && n == 0 {
		this := vm.stack[at+1]
		if this.kind != KindObject || len(src.elems) > 32 || len(src.elems) != int(src.alen) || src.shape.idxKeys != 0 || !vm.rt.isPlainArray(src) || !noHoles(src) {
			return false, nil
		}
		// Preserve both the hidden array charge and the spread charge
		// even though the fast path never allocates that array.
		if value, ok := vm.appendPacked(this.obj(), src.elems, allocObject+64*len(src.elems)); ok {
			clear(vm.stack[at:vm.sp])
			vm.stack[at] = value
			vm.sp = at + 1
			return true, nil
		}
		return false, nil
	}
	if fd := fo.fn; fd == nil || fd.kind != fkClosure || !fd.plain || fo.flags&ofCallable == 0 ||
		len(src.elems)+n > len(args) || len(src.elems) != int(src.alen) || src.shape.idxKeys != 0 ||
		!vm.rt.isPlainArray(src) || !noHoles(src) {
		return false, nil
	}
	this := vm.stack[at+1]
	copy(args[:], vm.stack[at+2:vm.sp-1])
	argc := n + copy(args[n:], src.elems)
	clear(vm.stack[at:vm.sp])
	vm.sp = at
	// Use the ordinary nested JS call, including its reentry and depth checks.
	vm.frames[len(vm.frames)-1].pc = int32(callPC)
	value, err := vm.callClosure(fo, this, args[:argc], nil, false)
	if err == nil {
		vm.push(value)
	}
	return true, err
}

// applyListFast reports whether o's elements are its whole argument list
// for apply (CreateListFromArrayLike) without observable lookups: a dense
// array, or an arguments object whose length is untouched, with no holes.
// For a mapped arguments object it returns the mapping (the mapped
// elements' values are in the parameters' environment slots).
func applyListFast(o *Object) (*argsExotic, bool) {
	if len(o.elems) > maxFastApplyArgs {
		return nil, false
	}
	var ax *argsExotic
	switch o.class {
	case classArray:
		if o.flags&ofExotic != 0 || len(o.elems) != int(o.alen) {
			return nil, false
		}
	case classArguments:
		if o.flags&ofExotic != 0 {
			var ok bool
			if ax, ok = o.ex.(*argsExotic); !ok {
				return nil, false
			}
		}
		// length is the first own property (createArguments)
		if len(o.slots) == 0 || len(o.shape.props) == 0 {
			return nil, false
		}
		if p := o.shape.props[0]; p.key.name != "length" || p.key.sym != nil || p.flags&pAccessor != 0 {
			return nil, false
		}
		if l := o.slots[0]; l.kind != KindNumber || l.num != float64(len(o.elems)) {
			return nil, false
		}
	default:
		return nil, false
	}
	for i := range o.elems {
		if o.elems[i].kind == kindEmpty {
			return nil, false
		}
	}
	return ax, true
}

// Small pushes often follow a run of empty literal allocations. Reserve
// space for a bounded number of subsequent literals, then sample again.
// Empty arrays that stay empty otherwise cost only their object header.
func (rt *Runtime) emptyArrayLiteral() *Object {
	if rt.arrayReserve == 0 {
		return rt.newArray(0)
	}
	rt.arrayReserve--
	rt.alloc(allocObject + 4*32)
	x := &objInline4{}
	x.o.shape, x.o.proto, x.o.class, x.o.flags = rt.arrayShape, rt.arrayProto, classArray, ofInline4
	x.o.elems = x.a[:0]
	return &x.o
}

func (rt *Runtime) newArrayPair(a, b Value) *Object {
	rt.alloc(allocObject + 64)
	x := &objInline2{a: [2]Value{a, b}}
	x.o.shape, x.o.proto, x.o.class, x.o.flags = rt.arrayShape, rt.arrayProto, classArray, ofInline2
	x.o.alen, x.o.elems = 2, x.a[:]
	return &x.o
}

// newArrayLit returns the array of an array literal with the elements
// vals (opArrayLit). Up to 4 elements share the object's allocation.
func (rt *Runtime) newArrayLit(vals []Value) *Object {
	n := len(vals)
	rt.alloc(allocObject + 32*n)
	var o *Object
	switch {
	case n <= 2:
		x := &objInline2{}
		o = &x.o
		o.elems = x.a[:n]
		o.flags = ofInline2
	case n <= 4:
		x := &objInline4{}
		o = &x.o
		o.elems = x.a[:n]
		o.flags = ofInline4
	default:
		o = &Object{elems: make([]Value, n)}
	}
	copy(o.elems, vals)
	o.shape, o.proto, o.class, o.alen = rt.arrayShape, rt.arrayProto, classArray, uint32(n)
	return o
}

// fastGet reads element i of a fixed-length typed array that is in
// bounds, as TypedArrayGetElement does, without the generic ByteOrder
// path; ok is false when the generic path must decide.
func (ta *typedArray) fastGet(i int) (Value, bool) {
	ab := ta.ab
	if ab.detached || ta.tracking || i < 0 || i >= ta.fixedLen {
		return Value{}, false
	}
	d := ab.data
	sz := taInfos[ta.kind].size
	if ta.offset+ta.fixedLen*sz > len(d) {
		return Value{}, false // out of bounds: length 0
	}
	off := ta.offset + i*sz
	var f float64
	switch ta.kind {
	case taFloat64:
		f = math.Float64frombits(binary.LittleEndian.Uint64(d[off : off+8]))
	case taFloat32:
		f = float64(math.Float32frombits(binary.LittleEndian.Uint32(d[off : off+4])))
	case taInt32:
		f = float64(int32(binary.LittleEndian.Uint32(d[off : off+4])))
	case taUint32:
		f = float64(binary.LittleEndian.Uint32(d[off : off+4]))
	case taUint8, taUint8Clamped:
		f = float64(d[off])
	case taInt8:
		f = float64(int8(d[off]))
	case taInt16:
		f = float64(int16(binary.LittleEndian.Uint16(d[off : off+2])))
	case taUint16:
		f = float64(binary.LittleEndian.Uint16(d[off : off+2]))
	default:
		return Value{}, false
	}
	return Value{kind: KindNumber, num: f}, true
}

// fastPut stores the number v at index i of a fixed-length typed array
// with a non-BigInt element type, as TypedArraySetElement does for a value
// that needs no conversion; an index out of bounds is a no-op. ok is false
// when the generic path must decide.
func (ta *typedArray) fastPut(i int, v float64) bool {
	ab := ta.ab
	if ab.detached || ta.tracking || i < 0 {
		return false
	}
	d := ab.data
	sz := taInfos[ta.kind].size
	if ta.offset+ta.fixedLen*sz > len(d) {
		return false
	}
	if i >= ta.fixedLen {
		return ta.kind <= taFloat64 // numeric kinds: ignored
	}
	off := ta.offset + i*sz
	switch ta.kind {
	case taFloat64:
		if v != v {
			binary.LittleEndian.PutUint64(d[off:off+8], 0x7FF8000000000000) // canonical NaN
		} else {
			binary.LittleEndian.PutUint64(d[off:off+8], math.Float64bits(v))
		}
	case taFloat32:
		if v != v {
			binary.LittleEndian.PutUint32(d[off:off+4], 0x7FC00000)
		} else {
			binary.LittleEndian.PutUint32(d[off:off+4], math.Float32bits(float32(v)))
		}
	case taInt32, taUint32:
		binary.LittleEndian.PutUint32(d[off:off+4], toUint32(v))
	case taInt8, taUint8:
		d[off] = byte(toUint32(v))
	case taInt16, taUint16:
		binary.LittleEndian.PutUint16(d[off:off+2], uint16(toUint32(v)))
	default:
		return false // Uint8Clamped, Float16, BigInt kinds
	}
	return true
}

// directMath handles only ordinary calls. Calls through call, apply
// and bind still use generic dispatch for the new native IDs.
func directMath(id uint8, this Value, args []Value) (Value, bool) {
	// Native calls on host receivers can be forwarded to host hooks.
	if nativeHostReceiver(this) {
		return Value{}, false
	}
	argc := len(args)
	// run1 clears the receiver only. Accept exact arities to guarantee
	// that every argument is a primitive Number on successful return.
	if id >= fastFloor && id <= fastMathCos {
		if argc == 1 || argc == 2 && (id == fastMathMin || id == fastMathMax) {
			return simpleMath(id, args)
		}
		return Value{}, false
	}
	switch id {
	case fastMathPow, fastMathAtan2:
		if argc == 2 && args[0].kind == KindNumber && args[1].kind == KindNumber {
			x, y := args[0].num, args[1].num
			if id == fastMathAtan2 {
				return Number(jsmath.Atan2(x, y)), true
			}
			if y == 2 {
				return Number(x * x), true
			}
			return Number(jsPow(x, y)), true
		}
	case fastMathHypot:
		var xs [4]float64
		if argc <= len(xs) {
			for i, a := range args {
				if a.kind != KindNumber {
					return Value{}, false
				}
				xs[i] = a.num
			}
			return Number(jsmath.Hypot(xs[:argc])), true
		}
	}
	return Value{}, false
}

// simpleMath shares primitive Number operations across direct calls
// and ordinary fast-native dispatch. The latter can ignore surplus
// arguments because it clears every stack slot on return.
func simpleMath(id uint8, args []Value) (Value, bool) {
	argc := len(args)
	switch id {
	case fastFloor:
		if argc < 1 || args[0].kind != KindNumber {
			return Value{}, false
		}
		return Value{kind: KindNumber, num: math.Floor(args[0].num)}, true
	case fastAbs:
		if argc < 1 || args[0].kind != KindNumber {
			return Value{}, false
		}
		return Value{kind: KindNumber, num: math.Abs(args[0].num)}, true
	case fastMathMin:
		if argc != 2 || args[0].kind != KindNumber || args[1].kind != KindNumber {
			return Value{}, false
		}
		a, b := args[0].num, args[1].num
		if a != a || b != b {
			return valNaN, true
		}
		if a < b || (a == 0 && b == 0 && math.Signbit(a)) {
			return args[0], true
		}
		return args[1], true
	case fastMathMax:
		if argc != 2 || args[0].kind != KindNumber || args[1].kind != KindNumber {
			return Value{}, false
		}
		a, b := args[0].num, args[1].num
		if a != a || b != b {
			return valNaN, true
		}
		if a > b || (a == 0 && b == 0 && !math.Signbit(a)) {
			return args[0], true
		}
		return args[1], true
	case fastMathSqrt:
		if argc < 1 || args[0].kind != KindNumber {
			return Value{}, false
		}
		return Number(math.Sqrt(args[0].num)), true
	case fastMathCeil:
		if argc < 1 || args[0].kind != KindNumber {
			return Value{}, false
		}
		return Number(math.Ceil(args[0].num)), true
	case fastMathRound:
		if argc < 1 || args[0].kind != KindNumber {
			return Value{}, false
		}
		x := args[0].num
		if x != x || math.IsInf(x, 0) || math.Abs(x) >= 1<<52 || x == 0 {
			return args[0], true
		}
		if x > 0 && x < 0.5 {
			return valZero, true
		}
		if x < 0 && x >= -0.5 {
			return Value{kind: KindNumber, num: math.Copysign(0, -1)}, true
		}
		return Value{kind: KindNumber, num: math.Floor(x + 0.5)}, true
	case fastMathSin:
		if argc < 1 || args[0].kind != KindNumber {
			return Value{}, false
		}
		return Number(jsmath.Sin(args[0].num)), true
	case fastMathCos:
		if argc < 1 || args[0].kind != KindNumber {
			return Value{}, false
		}
		return Number(jsmath.Cos(args[0].num)), true
	}
	return Value{}, false
}

// Append a bounded argument list only when the receiver's indexed writes
// and length update cannot invoke user code. The slice may be o.elems.
func (vm *vm) appendPacked(o *Object, args []Value, charge int) (Value, bool) {
	rt := vm.rt
	end := len(o.elems) + len(args)
	// Allow room for Function.prototype.call and its bound wrapper.
	if !fastArray(o) || end >= maxDenseElems || o.proto != rt.arrayProto || !rt.noIndexedProto ||
		rt.callDepth+3 > rt.maxCallDepth || rt.interruptFlag.Load() != 0 {
		return Value{}, false
	}
	const initial = 4
	reserve := cap(o.elems) == 0 && end > 0 && end < initial
	if end > cap(o.elems) {
		if end > 1<<20 {
			return Value{}, false
		}
		charge += 16 * end
		if reserve {
			charge += 32 * (initial - end)
		}
	}
	// Fall back before any state change if accounting could interrupt
	// execution or require publication of the native call frame.
	if charge > 0 {
		if rt.mem.inNative || rt.mem.alloc > rt.mem.trigger-int64(charge) || rt.memLimit > 0 && int64(charge) > rt.memLimit {
			return Value{}, false
		}
		rt.alloc(charge)
	}
	if reserve {
		rt.arrayReserve = 16
		o.elems = make([]Value, 0, initial)
	}
	if end <= cap(o.elems) {
		n := len(o.elems)
		o.elems = o.elems[:end]
		copy(o.elems[n:], args)
	} else {
		o.replaceElems(append(o.elems, args...))
	}
	o.alen = uint32(end)
	return Number(float64(end)), true
}
