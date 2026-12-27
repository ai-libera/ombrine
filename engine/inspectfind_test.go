package engine

import "testing"

func inspectPendingFind(t *testing.T) (target, tp *testPage, resume func()) {
	t.Helper()
	target = inspectEngineTarget(t, `<title>Find target</title><p id="first">First</p><p id="second">Second</p>`)
	tp = newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=element")
	waitText(t, tp, "Element ready", "Find target")
	resume = holdInspectTarget(t, target)
	ipAct(tp, formWith("op", "find"), map[string]string{"sel": "#first"}, "")
	tp.do(func(d *Doc) {
		if d.ds.ipage.insp.find == nil {
			t.Error("search not pending")
		}
	})
	return target, tp, resume
}

func TestInspectFindLeavePanel(t *testing.T) {
	t.Parallel()
	target, tp, resume := inspectPendingFind(t)
	ipAct(tp, formWith("op", "view"), nil, "view=console")
	tp.do(func(d *Doc) {
		if d.ds.ipage.insp.find != nil {
			t.Error("panel change retained the old search")
		}
	})
	resume()
	target.idle()
	tp.waitFor("Console snapshot", func(d *Doc) bool {
		st := d.ds.ipage.insp
		return st.snap.Answered && st.snap.View == "console" && !st.snapBusy
	})
	tp.do(func(d *Doc) {
		q := d.ds.inspectView()
		if inspectViewName(q) != "console" || q.Has("el") {
			t.Errorf("search changed panels after leaving Element: %v", q)
		}
	})
}

func TestInspectFindLatestSelection(t *testing.T) {
	t.Parallel()
	_, tp, resume := inspectPendingFind(t)
	ipAct(tp, formWith("op", "find"), map[string]string{"sel": "#second"}, "")
	resume()
	waitText(t, tp, "latest search", "p#second")
	tp.do(func(d *Doc) {
		if s := d.ds.ipage.insp; s.find != nil || s.snap.El == nil || s.snap.El.Label != "p#second" {
			t.Error("retired search changed the selection")
		}
	})
}

func TestInspectFindAfterNavigation(t *testing.T) {
	t.Parallel()
	target, tp, resume := inspectPendingFind(t)
	// Let the target finish its search but hold the answer on the
	// inspector queue until a different target document is current.
	deliver := holdInspectTarget(t, tp)
	resume()
	target.idle()
	target.load("data:text/html,<title>Replacement</title><p id=first>Different</p>")
	deliver()
	tp.do(func(d *Doc) { d.ds.inspectSnapshot(true) })
	waitText(t, tp, "new target", "Replacement")
	tp.do(func(d *Doc) {
		if d.ds.ipage.insp.find != nil || d.ds.inspectView().Has("el") {
			t.Error("the previous document's result selected a node")
		}
	})
}

func TestInspectFindTimeout(t *testing.T) {
	t.Parallel()
	target, tp, resume := inspectPendingFind(t)
	waitText(t, tp, "search timeout", "The page did not answer.")
	resume()
	target.idle()
	tp.do(func(d *Doc) { d.ds.inspectSnapshot(true) })
	tp.waitFor("recovery", func(d *Doc) bool {
		st := d.ds.ipage.insp
		return st.snap.Answered && !st.snapBusy
	})
	tp.do(func(d *Doc) {
		if d.ds.ipage.insp.find != nil || d.ds.inspectView().Has("el") {
			t.Error("timed-out search selected a node")
		}
	})
	ipAct(tp, formWith("op", "find"), map[string]string{"sel": "#second"}, "")
	waitText(t, tp, "new search after timeout", "p#second")
}
