package engine

import (
	"context"
	"sync/atomic"
)

// MoveInspectorTo moves a dock's debugging session into a newly opened
// about:inspect tab. The browser calls it after Navigate, off both page
// loops, then closes the old dock. No URL or page action initiates a move.
// Both inspector hosts must resolve the same tab to the same live target.
func (p *Page) MoveInspectorTo(ctx context.Context, dst, target *Page, id string, generation uint64) {
	if dst == nil || target == nil || p == dst || p == target || dst == target || id == "" {
		return
	}
	matches := func(page *Page) *inspectDoc {
		st := page.inspectState()
		if st == nil || page.closing.Load() || target.closing.Load() || target.AgentGeneration() != generation {
			return nil
		}
		q := page.cur.inspectView()
		if q.Get("tab") != id {
			return nil
		}
		if tgt := page.inspectTarget(q); tgt == nil || tgt.Page() != target {
			return nil
		}
		return st
	}

	// Page.do may time out with its callback still queued. Exactly one
	// owner must adopt or release the transferred sessions in that case.
	var moving atomic.Pointer[inspectDoc]
	release := func() {
		if st := moving.Swap(nil); st != nil {
			st.clearDebug()
			st.clearProfile()
			st.clearResponsive()
		}
	}
	defer release()
	if !p.do(ctx, "internal-page", func(d *Doc) {
		st := matches(p)
		if st == nil || ctx.Err() != nil || st.snap.page != target || st.snap.Internal || !st.snap.currentDocument() {
			return
		}
		moving.Store(st.leaveDock(d.ds))
		if ctx.Err() != nil {
			release()
		}
	}) || moving.Load() == nil {
		return
	}
	// Queue behind the browser's Navigate on the same task source.
	dst.do(ctx, "navigation", func(d *Doc) {
		fresh := matches(dst)
		if fresh == nil || ctx.Err() != nil || !d.ds.lastActivation.IsZero() ||
			fresh.debug != nil || fresh.profile != nil || fresh.responsive != nil {
			return
		}
		st := moving.Swap(nil)
		if st == nil {
			return
		}
		d.ds.ipage.insp = st
		if d.ds.parseDone {
			d.ds.inspectRender(false)
			d.ds.inspectSnapshot(true)
		}
	})
}

// Transfer only state with no pending work on the old inspector loop.
// Edits, pending evaluations and UI callbacks belong to the old document.
// Replacing the state pointer also retires any in-flight snapshot.
func (st *inspectDoc) leaveDock(ds *docState) *inspectDoc {
	ds.clearInspectHover()
	st.saveConsoleInput(ds)
	st.saveMapInput(ds)
	next := &inspectDoc{
		document: st.document + 1, snapped: st.snapped, snap: st.snap,
		debug: st.debug, step: st.step, pause: st.pause, pauseID: st.pauseID, frame: st.frame,
		points: st.points, pointNames: st.pointNames, pointRevision: st.pointRevision, watches: st.watches,
		maps: st.maps, source: st.source, command: st.command, evalSeq: st.evalSeq,
		profile: st.profile, responsive: st.responsive, baseline: st.baseline, heap: st.heap,
		accessOrder: st.accessOrder,
	}
	for _, ev := range st.evals {
		if !ev.Pending {
			next.evals = append(next.evals, ev)
		}
	}
	ds.ipage.insp = nil
	st.debug, st.profile, st.responsive = nil, nil, nil
	return next
}
