package js

import (
	"slices"
	"time"
)

// DebugLocal is a side-effect-free, bounded preview of a visible binding.
type DebugLocal struct{ Name, Value string }

// DebugFrame is an immutable preview of one active JavaScript call.
// Name is the execution name of the source and Function is the callee.
type DebugFrame struct {
	Function, Name, Source, Arguments string
	SourceID                          [32]byte
	Line, Column                      int
	Locals                            []DebugLocal
	Previews                          []DebugPreview // object bindings, by local name
}

type debugPause struct {
	step    DebugStep
	command chan string
}

// IsPaused checks for a live pause without copying any frame data.
func (s *DebugSession) IsPaused() bool {
	return s.pause.Load() != nil && !s.stopped.Load()
}

// Paused returns a snapshot of the active stack, without going through the
// runtime's (currently blocked) goroutine. Safe from any goroutine.
func (s *DebugSession) Paused() (DebugStep, bool) {
	p := s.pause.Load()
	if p == nil || s.stopped.Load() {
		return DebugStep{}, false
	}
	out := p.step
	out.Locals = slices.Clone(out.Locals)
	out.Frames = slices.Clone(out.Frames)
	for i := range out.Frames {
		out.Frames[i].Locals = slices.Clone(out.Frames[i].Locals)
		out.Frames[i].Previews = cloneDebugPreviews(out.Frames[i].Previews)
	}
	return out, true
}

// Continue wakes a paused interpreter. "resume" finishes a one-shot
// session or continues to the next hit of a persistent breakpoint.
// "into", "over" and "out" step to the next recorded source location, the
// next one outside deeper calls, or the caller, respectively. Exactly one
// command can claim a pause. Safe from any goroutine.
func (s *DebugSession) Continue(mode string) bool {
	return s.ContinueAt(0, mode)
}

// ContinueAt accepts a command only for the specified pause. A zero
// sequence takes the current pause. A delayed command from the UI must
// never resume a later hit of the same breakpoint.
func (s *DebugSession) ContinueAt(sequence uint64, mode string) bool {
	switch mode {
	case "resume", "into", "over", "out":
	default:
		return false
	}
	p := s.pause.Load()
	if p == nil || sequence != 0 && p.step.Sequence != sequence || !s.pause.CompareAndSwap(p, nil) {
		return false
	}
	p.command <- mode
	return true
}

// StartDebugPause arms one live breakpoint. A zero id and line select the
// next debugger statement. Otherwise the search has StartDebugLine's bounds.
// An unattended pause resumes automatically after one minute. Stepping
// ends when the current script returns or the recording fills.
func (rt *Runtime) StartDebugPause(s *DebugSession, id [32]byte, line int) {
	if s == nil || s.stopped.Load() {
		return
	}
	if line == 0 && id == [32]byte{} {
		rt.StartDebugTrace(s, true)
	} else if line > 0 && id != [32]byte{} {
		rt.StartDebugLine(s, id, line)
	} else {
		return
	}
	if d := rt.debug; d != nil && d.session == s {
		d.live = true
	}
}

// StartDebugBreakpoint arms a breakpoint that survives an explicit
// resume. As with StartDebugPause, a zero id and line select debugger
// statements. Stop, interruption and timeout remove the breakpoint.
func (rt *Runtime) StartDebugBreakpoint(s *DebugSession, id [32]byte, line int) {
	if s != nil && s.SetBreakpoints([]DebugBreakpoint{{SourceID: id, Line: line}}) {
		rt.StartDebugBreakpoints(s)
	}
}

// suspendDebugClock preserves only the unused part of the current time
// limit. Never clear a pending interruption or grant a fresh time limit.
func (rt *Runtime) suspendDebugClock() time.Duration {
	rt.interruptMu.Lock()
	defer rt.interruptMu.Unlock()
	lt := rt.timer
	if lt == nil || !lt.armed || lt.entry != rt.entryEpoch {
		return 0
	}
	remaining := time.Until(lt.deadline)
	if remaining <= 0 {
		return -1
	}
	lt.paused = true
	return remaining
}

func (rt *Runtime) restoreDebugClock(remaining time.Duration) {
	if remaining <= 0 {
		return
	}
	rt.interruptMu.Lock()
	defer rt.interruptMu.Unlock()
	lt := rt.timer
	lt.paused = false
	lt.deadline = time.Now().Add(remaining)
	if !lt.armed {
		lt.armed = true
		lt.t.Reset(remaining)
	}
}

func (rt *Runtime) awaitDebugger(s *DebugSession, step DebugStep) string {
	remaining := rt.suspendDebugClock()
	if remaining < 0 {
		s.stopped.Store(true)
		return "resume"
	}
	defer rt.restoreDebugClock(remaining)
	p := &debugPause{step: step, command: make(chan string, 1)}
	if s.BeforePause != nil && !s.stopped.Load() && rt.interruptFlag.Load() != flagInterrupt {
		s.BeforePause()
	}
	if s.AfterPause != nil {
		start := time.Now()
		defer func() { s.AfterPause(time.Since(start)) }()
	}
	s.pause.Store(p)
	defer s.pause.CompareAndSwap(p, nil)
	if s.stopped.Load() || rt.interruptFlag.Load() == flagInterrupt {
		s.stopped.Store(true)
		return "resume"
	}
	// Interrupt can also come from a memory ceiling or from the embedding
	// host during shutdown. Keep those signals independent of the inspector.
	interrupt := time.NewTicker(15 * time.Millisecond)
	defer interrupt.Stop()
	timeout := time.NewTimer(time.Minute)
	defer timeout.Stop()
	for {
		select {
		case cmd := <-p.command:
			return cmd
		case <-interrupt.C:
			if rt.interruptFlag.Load() == flagInterrupt {
				s.stopped.Store(true)
				return "resume"
			}
		case <-timeout.C:
			// A page in a loop must not immediately suspend again after
			// the user leaves an unattended pause.
			s.stopped.Store(true)
			return "resume"
		}
	}
}
