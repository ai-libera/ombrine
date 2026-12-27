package js

import (
	"strings"
	"sync/atomic"
	"weak"
)

// MaxDebugBreakpoints bounds an editable set on one interpreter.
const MaxDebugBreakpoints = 64

// DebugBreakpoint selects a complete script and a one-based line.
// A zero SourceID and Line select debugger statements, or, with Exception
// set, JavaScript exceptions (caught or uncaught). Only line breakpoints
// accept a Condition. See ValidDebugCondition.
type DebugBreakpoint struct {
	SourceID  [32]byte
	Line      int
	Condition string
	Exception bool
}

// DebugBreakpointStatus counts matching visits since the point was added
// or its condition last changed.
type DebugBreakpointStatus struct {
	DebugBreakpoint
	Hits uint64
}

// A set is published as a unit and is immutable except for the counters.
// No executing code, interpreter values or document data are shared here.
type debugPointSet struct {
	order             []*debugPoint
	sources           map[[32]byte]map[int]*debugPoint
	marker, exception *debugPoint
}

type debugPoint struct {
	DebugBreakpoint
	condition debugCondition
	hits      atomic.Uint64
}

func (set *debugPointSet) find(bp DebugBreakpoint) *debugPoint {
	switch {
	case set == nil:
		return nil
	case bp.Exception:
		return set.exception
	case bp.Line == 0:
		return set.marker
	default:
		return set.sources[bp.SourceID][bp.Line]
	}
}

// SetBreakpoints prepares or replaces a persistent set, including while
// paused. The interpreter checks the latest set before the next instruction.
// Identical points keep their counters. Invalid or duplicate entries leave
// the previous set unchanged. A competing edit can also fail. To remove
// the last point call Stop.
func (s *DebugSession) SetBreakpoints(points []DebugBreakpoint) bool {
	if len(points) == 0 || len(points) > MaxDebugBreakpoints || s.stopped.Load() {
		return false
	}
	old := s.points.Load()
	set := &debugPointSet{sources: make(map[[32]byte]map[int]*debugPoint)}
	for _, bp := range points {
		if bp.Line == 0 {
			if bp.SourceID != [32]byte{} || bp.Condition != "" {
				return false
			}
		} else if bp.Line < 0 || bp.SourceID == [32]byte{} || bp.Exception {
			return false
		}
		if set.find(bp) != nil {
			return false
		}
		p := old.find(bp)
		if p == nil || p.Condition != bp.Condition {
			if len(bp.Condition) > maxDebugCondition {
				return false
			}
			bp.Condition = strings.Clone(bp.Condition)
			c, ok := parseDebugCondition(bp.Condition)
			if !ok {
				return false
			}
			p = &debugPoint{DebugBreakpoint: bp, condition: c}
		}
		set.order = append(set.order, p)
		switch {
		case bp.Exception:
			set.exception = p
		case bp.Line == 0:
			set.marker = p
		default:
			lines := set.sources[bp.SourceID]
			if lines == nil {
				lines = make(map[int]*debugPoint)
				set.sources[bp.SourceID] = lines
			}
			lines[bp.Line] = p
		}
	}
	return !s.stopped.Load() && s.points.CompareAndSwap(old, set)
}

// Breakpoints returns a snapshot in the order supplied to SetBreakpoints.
// The last set remains available after Stop.
func (s *DebugSession) Breakpoints() []DebugBreakpointStatus {
	set := s.points.Load()
	if set == nil {
		return nil
	}
	out := make([]DebugBreakpointStatus, len(set.order))
	for i, p := range set.order {
		out[i] = DebugBreakpointStatus{p.DebugBreakpoint, p.hits.Load()}
	}
	return out
}

// StartDebugBreakpoints arms the set prepared by s.SetBreakpoints.
// Call on the interpreter goroutine, once per session.
func (rt *Runtime) StartDebugBreakpoints(s *DebugSession) {
	if s == nil || s.stopped.Load() || s.points.Load() == nil {
		return
	}
	// A host callback may arm a new set in an active stack.
	for i := range rt.vm.frames {
		rt.vm.frames[i].debugPC = 0
	}
	rt.debug = &debugRecording{session: s, live: true, point: &debugBreakpoint{}, remaining: debugInstructions}
	rt.setTracing(true)
}

// Cache a bounded number of instructions of the current function. A tight
// loop on an unrelated line need not consult the source map on every
// instruction. Drop the code pointer on exit from the runtime.
type debugBreakpoint struct {
	set       *debugPointSet
	code      *FuncCode
	lines     map[int]*debugPoint
	lastThrow weak.Pointer[Exception]
	locations [128]struct {
		word  int32 // PC + 1, zero for an empty slot
		point *debugPoint
	}
}

func (b *debugBreakpoint) at(pc int) *debugPoint {
	loc := &b.locations[pc%len(b.locations)]
	if loc.word != int32(pc+1) {
		line, _ := b.code.position(pc)
		loc.word, loc.point = int32(pc+1), b.lines[line]
	}
	return loc.point
}

// Each frame remembers its previous instruction independently. A later
// word on the same line is part of the same visit, even across a nested
// call or a set change. A backward edge starts a new visit within a loop.
func (b *debugBreakpoint) visit(vm *vm, d *debugRecording, f *frame, pc int) string {
	fc := f.code
	set := d.session.points.Load()
	if b.code != fc || b.set != set {
		b.code, b.set, b.lines = fc, set, nil
		if len(set.sources) > 0 && fc.source != nil && len(fc.lines) != 0 {
			b.lines = set.sources[d.sourceID(fc)]
			if b.lines != nil {
				clear(b.locations[:])
			}
		}
	}
	// A line and a debugger statement can refer to the same instruction.
	// Count both points in that case, but publish only one pause.
	reason := ""
	if set.marker != nil && fc.code[pc] == opDebugger {
		set.marker.hits.Add(1)
		reason = "debugger"
	}
	prev := f.debugPC
	f.debugPC = int32(pc + 1)
	if b.lines != nil {
		if p := b.at(pc); p != nil && (prev == 0 || f.debugPC <= prev || b.at(int(prev-1)) != p) &&
			p.condition.matches(vm, f, pc) {
			p.hits.Add(1)
			reason = "line"
		}
	}
	return reason
}

func (rt *Runtime) rearmBreakpoint(d *debugRecording) {
	d.mode = ""
	d.remaining = debugInstructions
	rt.setTracing(!d.session.stopped.Load() && rt.interruptFlag.Load() != flagInterrupt)
}

func (rt *Runtime) finishDebugEntry(d *debugRecording) {
	if d.point == nil {
		// A one-shot search can span callbacks until it first pauses.
		if d.mode != "" {
			d.live = false
			rt.setTracing(false)
		}
		return
	}
	if rt.interruptFlag.Load() == flagInterrupt {
		d.session.Stop()
	}
	d.point.code = nil
	d.point.lastThrow = weak.Pointer[Exception]{}
	d.last = weak.Pointer[FuncCode]{}
	rt.rearmBreakpoint(d)
	if d.session.stopped.Load() {
		// Keep the previews for review. Drop all active search state.
		d.live, d.waiting = false, false
		rt.setTracing(false)
		d.point, d.ids = nil, nil
	}
}

// An exception can cross several interpreter entries through native
// callbacks, or pass through compiler-generated cleanup code. Pause only
// at its original throw site. A later explicit throw, even of the same
// value, creates a new Exception and is a distinct event.
func (vm *vm) debugException(f *frame, pc int, err error) error {
	d := vm.rt.debug
	if d.point == nil || d.session.stopped.Load() {
		return err
	}
	p := d.session.points.Load().exception
	e, ok := err.(*Exception)
	if p == nil || !ok || e == nil || d.point.lastThrow.Value() == e {
		return err
	}
	d.point.lastThrow = weak.Make(e)
	fc := f.code
	if fc.source == nil || pc < 0 || pc >= len(fc.code) || fc.code[pc] == opRethrow {
		return err
	}
	line, col := fc.position(pc)
	// makeException already computed this without invoking accessors.
	// In particular, do not request the (possibly lazy) error stack.
	msg := e.msg
	if len(msg) > 512 {
		msg = msg[:512] + "…"
	}
	if msg == "" {
		msg = vm.debugValue(e.Value)
	}
	msg = strings.Clone(strings.ToValidUTF8(msg, "�"))
	p.hits.Add(1)
	vm.recordDebugStep(d, f, pc, line, col, "exception", msg)
	if vm.rt.interruptFlag.Load() == flagInterrupt {
		// Interrupt takes priority over a pending catchable exception.
		if intr := vm.rt.checkInterrupt(); intr != nil {
			return intr
		}
	}
	return err
}
