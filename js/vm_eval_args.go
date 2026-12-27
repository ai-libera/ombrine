package js

// privateEvalArgs returns a one-based function slot if direct eval is
// the only way to observe the implicit arguments binding. Reject nested
// functions, dynamic access, overwriting an actual, and any ordinary
// reference to that slot (even one at another lexical depth). This runs
// before fusion, so each load and store is visible.
func privateEvalArgs(fc *FuncCode, c []int32) uint8 {
	if fc.isTopLevel || fc.isEval || fc.isGen || fc.isAsync || fc.isClassCtor || fc.isArrow || !fc.simpleParams || len(fc.funcs) != 0 || len(c) < 16 || c[0] != opPushScope || uint(c[1]) >= uint(len(fc.descs)) {
		return 0
	}
	d := fc.descs[c[1]]
	if !d.isFuncScope {
		return 0
	}
	for _, k := range fc.names {
		if k.sym == nil && k.name == "arguments" {
			return 0
		}
	}
	slot := int32(-1)
	called := false
	for i := 0; i < len(c); {
		step := 1 + opInfo[c[i]].n
		switch c[i] {
		case opArguments:
			if slot >= 0 || i+3 >= len(c) || c[i+1] != opPutEnv || c[i+2] != 0 {
				return 0
			}
			slot = c[i+3]
			if slot < 0 || slot >= 255 || uint(slot) >= uint(len(d.names)) || d.names[slot] != "arguments" {
				return 0
			}
			i += 4
			continue
		case opGetEnv, opGetEnvChk, opPutEnv, opPutEnvChk:
			if c[i+2] == slot {
				return 0
			}
		case opCallEval, opCallEvalSpread:
			if slot < 0 {
				return 0
			}
			called = true
		case opClass, opClosure, opPushWith, opPutArg:
			return 0
		}
		i += step
	}
	if !called {
		return 0
	}
	return uint8(slot + 1)
}

// Restore the binding before compilation or running arbitrary eval code.
// The frame may currently be inside a nested block or catch scope.
func (vm *vm) publishEvalArgs(f *frame) {
	d := f.code.descs[f.code.code[1]]
	e := f.env
	for e.desc != d {
		e = e.parent
	}
	i := int(f.code.evalArgSlot) - 1
	e.slots[i] = vm.materializeArgumentsAt(f, e).Value()
}
