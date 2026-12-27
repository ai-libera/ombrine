package js

// DebugSampleFrame describes a function declaration and the instruction
// active in that frame. Name is a bounded copy of the compiler's name.
type DebugSampleFrame struct {
	Name                  string
	Declaration, Location DebugLocation
}

// DebugSample holds at most twelve detached frames, newest first. The
// walk stops at the first unregistered frame. Truncated covers either
// limit, including an empty sample when the leaf is not registered.
type DebugSample struct {
	Frames    []DebugSampleFrame
	Truncated bool
}

type stackSampler struct {
	sample    func(DebugSample) bool
	remaining int
	state     uint32
}

// SetStackSampler samples every 4096–8191 instruction dispatches across
// interpreter entries, with deterministic jitter to avoid matching a
// loop's period. This measures dispatches, not elapsed time. Install and
// clear (nil) on the runtime goroutine. The callback runs there too and
// must not reenter JavaScript. Returning false stops sampling immediately.
func (rt *Runtime) SetStackSampler(sample func(DebugSample) bool) {
	rt.sampler = nil
	if sample != nil {
		rt.sampler = &stackSampler{sample: sample}
		rt.sampler.reset()
	}
	rt.dispatchHook = rt.tracing || rt.sampler != nil
}

func (rt *Runtime) setTracing(on bool) {
	rt.tracing = on
	rt.dispatchHook = on || rt.sampler != nil
}

func (s *stackSampler) reset() {
	// High bits of an independent LCG. Never perturb Math.random().
	s.state = s.state*1664525 + 1013904223
	s.remaining = 4096 + int(s.state>>20)
}

func (vm *vm) sampleStack(s *stackSampler, pc int) {
	s.reset()
	rt := vm.rt
	depth := len(vm.frames)
	var out DebugSample
	for i := depth - 1; i >= 0 && i >= depth-12; i-- {
		fc := vm.frames[i].code
		entry := rt.debugLocationAt(fc, posFuncStart)
		if entry.Line == 0 {
			break
		}
		key := pc
		if i != depth-1 {
			key = vm.debugCallerKey(i)
		} else if !rt.tracing {
			key = fc.positionKey(pc)
		}
		loc := rt.debugLocationAt(fc, key)
		if loc.Line == 0 {
			break
		}
		if out.Frames == nil {
			out.Frames = make([]DebugSampleFrame, 0, min(depth, 12))
		}
		out.Frames = append(out.Frames, DebugSampleFrame{previewText(fc.name), entry, loc})
	}
	out.Truncated = len(out.Frames) != depth
	if !s.sample(out) && rt.sampler == s {
		rt.SetStackSampler(nil)
	}
}

// dispatchHookStep runs the debugger and sampler work for the instruction
// at pc, out of line so the dispatch loop keeps only the flag test. It
// returns the opcode to run and whether an interrupt is pending (vm.sp
// and f.pc are then current).
//
//go:noinline
func (vm *vm) dispatchHookStep(f *frame, pc, sp int, op int32) (int32, bool) {
	rt := vm.rt
	if s := rt.sampler; s != nil {
		s.remaining--
		if s.remaining == 0 {
			vm.sampleStack(s, pc)
		}
	}
	// A debugger statement passes through the slow layer once.
	// Sampling alone must not split fused instructions.
	if rt.tracing && op != opDebugger {
		vm.debugStep(f, pc)
		op = debugOpcode[op]
	}
	if rt.interruptFlag.Load() == flagInterrupt {
		vm.sp = sp
		f.pc = int32(pc)
		return op, true
	}
	return op, false
}
