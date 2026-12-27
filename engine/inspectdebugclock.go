package engine

import (
	"context"
	"time"
)

// A Console evaluation can hit a breakpoint in its own script or in a
// callback that resolves its promise. Only the target loop publishes a
// new clock. Waiters read one consistent pair, including during a step
// straight from one pause to another.
type inspectDebugClock struct {
	waited  time.Duration
	resumed chan struct{} // nil while running
}

func (p *Page) inspectClock() inspectDebugClock {
	if c := p.debugClock.Load(); c != nil {
		return *c
	}
	return inspectDebugClock{}
}

func (p *Page) beforeInspectPause() {
	p.debugClock.Store(&inspectDebugClock{waited: p.inspectClock().waited, resumed: make(chan struct{})})
}

// Keep the clock stopped through the interval between a Resume command
// on the inspector loop and the interpreter actually running again.
// As for afterDialog, preserve the work done before the pause.
func (p *Page) afterInspectPause(waited time.Duration) {
	if busy := p.busySince.Load(); busy != 0 && !p.ab.frozen.Load() {
		p.busySince.CompareAndSwap(busy, busy+int64(waited))
	}
	if c := p.inspectClock(); c.resumed != nil {
		p.debugClock.Store(&inspectDebugClock{waited: c.waited + waited})
		close(c.resumed)
	}
}

// Keep the normal Console timeout, excluding only time spent parked in
// the debugger. Its independent unattended-pause timeout still applies.
// The timer only needs to consult the clock if the command is still
// pending after the initial budget. MCP callers retain their own deadlines.
func (p *Page) inspectEvalContext(gen uint64) (context.Context, context.CancelFunc) {
	initial := p.inspectClock()
	if initial.resumed != nil {
		// A stale command submitted just before a pause cannot enter
		// JavaScript. Don't credit it time from an earlier pause.
		return context.WithTimeout(context.Background(), inspectEvalTimeout)
	}
	ctx, cancel := context.WithCancel(context.Background())
	deadline := time.Now().Add(inspectEvalTimeout)
	timer := time.AfterFunc(inspectEvalTimeout, func() {
		defer cancel()
		for {
			c := p.inspectClock()
			if ds := p.running.Load(); ds == nil || ds.gen != gen {
				return
			}
			if c.resumed != nil {
				select {
				case <-ctx.Done():
					return
				case <-c.resumed:
					continue
				}
			}
			left := time.Until(deadline) + (c.waited - initial.waited)
			if left <= 0 {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(left):
			}
		}
	})
	return ctx, func() {
		timer.Stop()
		cancel()
	}
}
