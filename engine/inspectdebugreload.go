package engine

import (
	"sync/atomic"

	"browser/internal/origin"
	"browser/js"
)

// An inspector owns one chain of sessions. A reload can atomically exchange
// the current session for a fresh one. Closing the inspector retires the
// chain, including a handoff that is still in flight on the target loop.
type inspectBreakpointOwner struct {
	current atomic.Pointer[inspectDebug]
}

// A timeout, a one-shot pause and an ordinary recording cannot be rearmed.
func (d *inspectDebug) armedForReload() bool {
	return d != nil && d.owner != nil && d.owner.current.Load() == d && !d.session.Stopped()
}

// Only Page.Reload goes through here. A second command can arrive when
// the previous navigation is fetching, or between install and rebind.
// Resolve the handoff on the target loop in either case.
func (p *Page) browserReload(debug *inspectDebug) {
	if current := p.debugPause.Load(); current.armedForReload() {
		debug = current
		p.releaseDebugger()
	} else if debug == nil {
		p.mu.Lock()
		if p.nav != nil {
			debug = p.nav.req.reloadDebug
		}
		p.mu.Unlock()
	}
	p.reloadWithDebugger(false, debug)
	p.restoreReloadDebugger(debug)
}

// A canceled beforeunload prompt or a stopped fetch leaves the old
// document installed. Only restore the detached definitions if the same
// inspector still owns them and no replacement navigation is pending.
func (p *Page) restoreReloadDebugger(debug *inspectDebug) {
	if debug != nil && debug.current() && p.debugPause.Load() == nil {
		p.mu.Lock()
		pending := p.nav != nil
		p.mu.Unlock()
		if !pending {
			debug.rebind(p.cur)
		}
	}
}

func (d *inspectDebug) canReload(ds *docState) bool {
	if ds == nil || ds.p != d.page || ds.parent != nil || ds.unloaded || !ds.scripting ||
		ds.url == nil || agentInternal(ds) || d.url == "" || d.url != ds.urlString() {
		return false
	}
	switch ds.url.Scheme {
	case "https", "http":
		return origin.SameOriginURL(ds.org, ds.url)
	case "file":
		// File documents have unique opaque origins. A browser reload
		// can only carry definitions for the identical file URL.
		return ds.org.IsFile()
	}
	return false
}

// rebind runs after a verified reload commits, before even parser-blocking
// scripts run. Each line is still matched by execution name, original
// script text and parse goal. Never pass a VM object, paused scope, history
// or hit counter from one document to another.
func (d *inspectDebug) rebind(ds *docState) {
	if d.owner == nil || d.owner.current.Load() != d || !d.canReload(ds) {
		return
	}
	rt := scriptRuntime(ds)
	if rt == nil {
		return
	}
	next := &inspectDebug{page: ds.p, gen: ds.gen, live: true, keep: true, url: d.url, owner: d.owner}
	next.session.BeforePause = next.beforePause
	next.session.AfterPause = next.page.afterInspectPause
	if !next.session.SetBreakpoints(d.definitions()) || !d.owner.current.CompareAndSwap(d, next) {
		return
	}
	if !ds.p.debugPause.CompareAndSwap(nil, next) || next.session.Stopped() {
		ds.p.debugPause.CompareAndSwap(next, nil)
		next.session.Stop()
		return
	}
	// Publish the definitions before checking the queue. An overlapping
	// reload either detached them itself or will find them in browserReload.
	// Never park an intermediate document ahead of that queued command.
	if ds.p.queuedReloads.Load() > 0 {
		return
	}
	rt.StartDebugBreakpoints(&next.session)
}

// beforePause runs on the target loop, just before the interpreter parks.
// The inspector can read this copy even when the first script in a new
// document has suspended before the usual asynchronous snapshot.
func (d *inspectDebug) beforePause() {
	ds := d.page.cur
	if ds == nil || ds.gen != d.gen || !ds.scripting || ds.unloaded || agentInternal(ds) {
		return
	}
	doc := &Doc{ds: ds}
	d.page.inspectEpoch.Add(1)
	snap := inspectTake(doc, "", false)
	snap.Sources, snap.SourcesLimited = inspectSources(doc)
	snap.SourcesReady, snap.DebugReady, snap.Answered, snap.Recording = true, true, true, true
	d.frozen.Store(&snap)
	d.page.beforeInspectPause()
}

// trackDebugger runs only on the inspector loop. The per-document pointer
// distinguishes even consecutive pauses with identical sequence numbers.
func (st *inspectDoc) trackDebugger() {
	if d := st.debug; d != nil && d.owner != nil {
		if cur := d.owner.current.Load(); cur != nil && cur != d {
			st.debug = cur
			st.pause = nil
			st.frame = 0
			st.step = 0
		}
	}
}

// A target might commit while a snapshot of the old document is in
// flight. The generation field is immutable after publication by install.
func (d *inspectDebug) current() bool {
	ds := d.page.running.Load()
	return ds != nil && ds.gen == d.gen && (d.owner == nil || d.owner.current.Load() == d)
}

func (d *inspectDebug) definitions() []js.DebugBreakpoint {
	status := d.session.Breakpoints()
	points := make([]js.DebugBreakpoint, len(status))
	for i := range status {
		points[i] = status[i].DebugBreakpoint
	}
	return points
}
