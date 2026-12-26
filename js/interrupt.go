package js

// Interrupted reports whether the runtime has a pending termination
// (from Interrupt, the time limit, or the memory limit). It is cheap,
// side-effect-free (it does not run a memory measurement walk), and
// safe to call from any goroutine.
func (rt *Runtime) Interrupted() bool {
	if rt == nil {
		return false
	}
	return rt.interruptFlag.Load() == flagInterrupt
}

// InterruptError returns the pending *InterruptedError when Interrupted()
// is true, or nil otherwise. It is side-effect-free and safe to call
// from any goroutine.
func (rt *Runtime) InterruptError() error {
	if rt == nil || rt.interruptFlag.Load() != flagInterrupt {
		return nil
	}
	rt.interruptMu.Lock()
	r := rt.interruptReason
	rt.interruptMu.Unlock()
	if r == nil {
		r = "interrupted"
	}
	return &InterruptedError{Reason: r}
}
