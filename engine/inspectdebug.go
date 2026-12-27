package engine

import (
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"browser/internal/i18n"
	"browser/js"
)

// A recording belongs to this inspector and one top-level document.
// Only the definitions of persistent breakpoints can survive a reload.
type inspectDebug struct {
	page    *Page
	gen     uint64
	session js.DebugSession
	line    int
	live    bool
	keep    bool
	url     string
	owner   *inspectBreakpointOwner
	frozen  atomic.Pointer[inspectSnap]
}

// stopDebug wakes the target even if a reload replaced the runtime while
// a stop command was being delivered. Keep the final trace for inspection.
func (st *inspectDoc) stopDebug() {
	d := st.debug
	if d == nil {
		return
	}
	if d.owner != nil {
		if cur := d.owner.current.Swap(nil); cur != nil {
			d = cur
		}
	}
	d.session.Stop()
	d.page.debugPause.CompareAndSwap(d, nil)
	d.frozen.Store(nil)
	st.pause = nil
	st.frame = 0
	st.pointNames, st.points = nil, nil
	st.pointRevision++
	st.snap.Recording = false
}

func (st *inspectDoc) clearDebug() {
	if d := st.debug; d != nil {
		st.stopDebug()
		d.page.postGen("internal-page", d.gen, func() {
			if ds := d.page.docs[d.gen]; ds != nil {
				if rt := scriptRuntime(ds); rt != nil {
					rt.ClearDebugTrace(&d.session)
				}
			}
		})
	}
	st.debug = nil
	st.step = 0
	st.snap.Steps = nil
	st.snap.Recording = false
	st.snap.DebugReady = false
}

// A stale form must not act on a different pause, even on the next visit
// to the same instruction, nor start running code after an auto-resume.
func (st *inspectDoc) acceptsPause(q url.Values) bool {
	if st.pause == nil {
		return !q.Has("pause")
	}
	if st.debug == nil || !st.debug.current() || q.Get("pause") != strconv.FormatUint(st.pauseID, 10) {
		return false
	}
	p, ok := st.debug.session.Paused()
	return ok && p.Sequence == st.pause.Sequence
}

func (st *inspectDoc) debugAction(tgt InspectTarget, cmd string, once bool) {
	switch cmd {
	case "resume", "into", "over", "out":
		if st.debug != nil && st.pause != nil && st.debug.session.ContinueAt(st.pause.Sequence, cmd) {
			st.pause = nil
			st.frame = 0
		}
	case "prev":
		st.step = max(0, st.step-1)
	case "next":
		if st.step+1 < len(st.snap.Steps) {
			st.step++
		}
	case "stop", "remove":
		st.stopDebug()
	case "clear":
		st.clearDebug()
	case "record", "wait", "pause", "exception":
		if st.pause == nil {
			st.startDebug(tgt, cmd, [32]byte{}, 0, once)
		}
	}
}

func (st *inspectDoc) startDebug(tgt InspectTarget, cmd string, id [32]byte, line int, once bool) bool {
	if cmd == "exception" || cmd == "pause" && !once {
		return st.addPoint(tgt, js.DebugBreakpoint{SourceID: id, Line: line, Exception: cmd == "exception"})
	}
	return st.startSession(tgt, cmd, id, line, nil)
}

func (st *inspectDoc) startSession(tgt InspectTarget, cmd string, id [32]byte, line int, points []js.DebugBreakpoint) bool {
	if tgt == nil || !st.snap.Scripting || st.snap.Internal || !st.snap.Answered || st.pause != nil {
		return false
	}
	tp := tgt.Page()
	if tp == nil || tp != st.snap.page {
		return false
	}
	d := &inspectDebug{page: tp, gen: st.snap.gen, line: line, live: cmd == "pause", keep: len(points) != 0}
	if !d.current() {
		return false
	}
	if d.keep {
		if !d.session.SetBreakpoints(points) {
			return false
		}
		d.owner = &inspectBreakpointOwner{}
		d.owner.current.Store(d)
		if len(st.snap.URL) <= 8192 {
			d.url = st.snap.URL
		}
	}
	if d.live {
		d.session.BeforePause = d.beforePause
		d.session.AfterPause = tp.afterInspectPause
	}
	st.clearDebug()
	if !tp.postGen("internal-page", d.gen, func() {
		ds := tp.cur
		if ds == nil || ds.gen != d.gen || !ds.scripting || agentInternal(ds) || d.session.Stopped() {
			return
		}
		if rt := scriptRuntime(ds); rt != nil {
			// A runtime has a single debugger, even if a second inspector
			// was opened for the same target.
			tp.releaseDebugger()
			if d.live {
				tp.debugPause.Store(d)
				if d.session.Stopped() {
					tp.debugPause.CompareAndSwap(d, nil)
					return
				}
				if d.keep {
					rt.StartDebugBreakpoints(&d.session)
				} else {
					rt.StartDebugPause(&d.session, id, line)
				}
			} else if line > 0 {
				rt.StartDebugLine(&d.session, id, line)
			} else {
				rt.StartDebugTrace(&d.session, cmd == "wait")
			}
		}
	}) {
		return false
	}
	st.debug = d
	st.pointRevision++
	return true
}

// A suspended interpreter cannot answer Page.Do. Only read an immutable
// snapshot on this loop. In-flight ordinary snapshots are ignored.
func (ds *docState) inspectPause() bool {
	st := ds.ipage.insp
	st.trackDebugger()
	d := st.debug
	if d == nil || !d.live {
		return false
	}
	tgt := ds.p.inspectTarget(ds.inspectView())
	if tgt == nil || tgt.Page() != d.page {
		st.clearDebug()
		return false
	}
	step, paused := d.session.Paused()
	if paused && (st.pause == nil || step.Sequence != st.pause.Sequence) {
		s := d.frozen.Load()
		if s == nil || !d.current() {
			return false
		}
		if st.snap.page != s.page || st.snap.gen != s.gen || st.snap.commit != s.commit {
			ds.resetInspectDocument(*s)
		} else if len(st.snap.Sources) != len(s.Sources) {
			st.source.view = nil
		}
		st.snap, st.snapped = *s, true
		st.databases.leave()
		st.pauseID++
		st.pause = &step
		st.frame = 0
		ds.inspectRender(false)
		if ds.scrollY != 0 || ds.scrollX != 0 {
			// A new stop must expose the controls even if the developer
			// was reading the bottom of a long script or Console log.
			ds.scrollTo(0, 0)
			ds.ipage.shiftAt = time.Now()
		}
	} else if !paused && st.pause != nil {
		st.pause = nil
		st.frame = 0
		ds.inspectRender(false)
	} else if paused && ds.inspectSignature() != st.sig {
		// Network and Console can change without running page script.
		ds.inspectRender(false)
	}
	return paused
}

func (p *Page) releaseDebugger() {
	if d := p.debugPause.Swap(nil); d != nil {
		d.session.Stop()
	}
}

// A selected frame is a value-only view. No evaluation or lookup can
// enter the suspended interpreter or cause a getter to run.
func (st *inspectDoc) selectedFrame() js.DebugStep {
	p := *st.pause
	if st.frame > 0 && st.frame < len(p.Frames) {
		f := p.Frames[st.frame]
		p.Name, p.Line, p.Column, p.SourceID = f.Name, f.Line, f.Column, f.SourceID
		p.Source, p.Arguments, p.Locals = f.Source, f.Arguments, f.Locals
	}
	return p
}

func (st *inspectDoc) lookupLocal(name string) (string, bool) {
	if name != "" && len(name) <= 128 && st.pause != nil {
		for _, v := range st.selectedFrame().Locals {
			if v.Name == name {
				return inspectText(v.Value, 1024), true
			}
		}
	}
	return "", false
}

// localAction is intentionally distinct from the ordinary Console form.
// A delayed name lookup must never become JavaScript source after Resume.
func (st *inspectDoc) localAction(q url.Values) {
	if st.pause == nil || !st.acceptsPause(q) || !st.validFrame(q) {
		return
	}
	name := strings.TrimSpace(lastValue(q["local"]))
	if name == "" || len(name) > 128 {
		return
	}
	value, ok := st.lookupLocal(name)
	if !ok {
		value = i18n.T("inspectdebug.no_binding", "No preview for this name in the selected frame.")
	}
	st.addEval(inspectEval{Src: inspectText(name, 128), Result: value, Err: !ok, values: st.bindingObject(name)})
}

func (st *inspectDoc) validFrame(q url.Values) bool {
	return q.Get("frame") == strconv.Itoa(st.frame)
}

// handleDebugger runs only for a trusted form naming the displayed
// document. Controls outside the Debugger pane have their own narrow
// commands so changing the view cannot start a new recording.
func (st *inspectDoc) handleDebugger(tgt InspectTarget, q url.Values, op string) {
	view, cmd := inspectViewName(q), lastValue(q["cmd"])
	switch op {
	case "objects":
		st.valueAction(q)
		return
	case "local":
		if view == "console" {
			st.localAction(q)
		}
		return
	case "debugbar":
		if st.pause != nil {
			switch cmd {
			case "debug":
				q.Set("view", "debug")
			case "resume":
				st.debugAction(tgt, cmd, false)
			}
		}
		return
	}
	if view != "debug" {
		return
	}
	switch op {
	case "point":
		st.pointAction(q)
	case "frame":
		if st.pause != nil {
			if i, err := strconv.Atoi(q.Get("pick")); err == nil && i >= 0 && i < len(st.pause.Frames) {
				st.frame = i
			}
		}
	case "watch":
		if st.pause != nil && st.validFrame(q) {
			st.watchAction(q)
		}
	case "debug":
		switch cmd {
		case "pause", "record", "wait", "exception", "stop", "remove", "clear":
			if q.Get("revision") != strconv.FormatUint(st.pointRevision, 10) {
				return
			}
		}
		if !st.snap.Answered {
			switch cmd {
			case "resume", "into", "over", "out", "remove":
			default:
				return
			}
		}
		if cmd == "source" {
			if st.pause == nil {
				st.sourceAction(tgt, q)
			} else if st.validFrame(q) {
				f := st.selectedFrame()
				if st.openSource(f.SourceID, f.Line, f.Column) {
					q.Set("view", "sources")
				}
			}
			return
		}
		if st.activePoints() && (cmd == "record" || cmd == "wait" || cmd == "pause" && q.Get("once") == "1") {
			return
		}
		st.debugAction(tgt, cmd, q.Get("once") == "1")
	}
}

func (st *inspectDoc) watchAction(q url.Values) {
	if name := q.Get("forget"); name != "" {
		for i, w := range st.watches {
			if w == name {
				st.watches = append(st.watches[:i], st.watches[i+1:]...)
				return
			}
		}
		return
	}
	name := strings.TrimSpace(lastValue(q["binding"]))
	if name == "" || len(name) > 128 || agentClean(name, 0) != name {
		return
	}
	for _, w := range st.watches {
		if w == name {
			return
		}
	}
	if len(st.watches) >= 16 {
		st.debugError = i18n.T("inspectdebug.watch_limit", "Remove a watched name before adding another. The limit is 16.")
		return
	}
	st.watches = append(st.watches, name)
}
