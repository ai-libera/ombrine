package js

// DebugLocation identifies one instruction in an embedder-registered,
// complete script. Line and Column are one-based (UTF-16 columns).
// A zero location means there is no such script at this call site.
type DebugLocation struct {
	SourceID     [32]byte
	Line, Column int
}

// DebugCaller returns the current script's call site while a native host
// function runs. Call on the runtime goroutine. Use the identity attached
// at compilation instead of inspecting Error.stack, walking live values
// or hashing the script on every fetch and log message.
func (rt *Runtime) DebugCaller() DebugLocation {
	return rt.debugLocation(false)
}

// DebugEntry returns the start of the active function in a registered
// script. An entry profiler can call this on the runtime goroutine to
// link a callback to its declaration, even if its first instruction is
// several lines into the body.
func (rt *Runtime) DebugEntry() DebugLocation {
	return rt.debugLocation(true)
}

func (rt *Runtime) debugLocation(entry bool) DebugLocation {
	if rt.bytecode == nil || len(rt.vm.frames) == 0 {
		return DebugLocation{}
	}
	f := &rt.vm.frames[len(rt.vm.frames)-1]
	fc := f.code
	key := posFuncStart
	if !entry && fc != nil {
		key = fc.positionKey(int(f.pc))
	}
	return rt.debugLocationAt(fc, key)
}

func (rt *Runtime) debugLocationAt(fc *FuncCode, key int) DebugLocation {
	if rt.bytecode == nil || fc == nil || fc.isEval || fc.unit == nil || fc.unit.debugCode == nil {
		return DebugLocation{}
	}
	s := fc.unit.debugCode
	if rt.bytecode.scripts[s.id] != s {
		return DebugLocation{}
	}
	line, col := fc.positionAt(key)
	if line < 1 || col < 1 {
		return DebugLocation{}
	}
	return DebugLocation{SourceID: s.id, Line: line, Column: col}
}
