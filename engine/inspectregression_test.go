package engine

import (
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func holdInspectTarget(t *testing.T, target *testPage) func() {
	t.Helper()
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	resume := func() { once.Do(func() { close(release) }) }
	t.Cleanup(resume)
	if !target.post("internal-page", func() {
		close(started)
		<-release
	}) {
		t.Fatal("could not hold the target loop")
	}
	<-started
	return resume
}

func TestInspectTimeoutPreservesDocumentState(t *testing.T) {
	t.Parallel()
	target := loadPage(t, `<title>Busy target</title>`)
	host := fakeInspectHost{"t": {page: target.Page}}
	tp := newInspectPage(t, host, "tab=t")
	waitText(t, tp, "console input", "Code typed here runs in")
	tp.waitFor("first answer", func(d *Doc) bool { return !d.ds.ipage.insp.snapBusy })
	resume := holdInspectTarget(t, target)
	var document uint64
	tp.do(func(d *Doc) {
		st := d.ds.ipage.insp
		document = st.document
		st.baseline = &inspectMemory{Nodes: 1}
		st.watches = []string{"counter"}
		st.engine.held = &inspectTreeView{Frozen: true}
		d.Document().GetElementByID("src").SetValue("document.title")
		d.ds.inspectSnapshot(true)
	})
	waitText(t, tp, "timeout", "The page is not answering")
	assertState := func(d *Doc) {
		st := d.ds.ipage.insp
		if st.document != document || st.baseline == nil || len(st.watches) != 1 || st.watches[0] != "counter" || st.engine.held == nil {
			t.Error("refresh lost document state")
		}
		if got := d.Document().GetElementByID("src").Value(); got != "document.title" {
			t.Errorf("unsent evaluation = %q", got)
		}
	}
	tp.do(func(d *Doc) {
		assertState(d)
		st := d.ds.ipage.insp
		if st.snap.Answered {
			t.Error("timed-out answer was eligible for commands")
		}
		d.ds.p.inspectEval(st, host["t"], "document.title")
		if len(st.evals) != 0 {
			t.Error("evaluation was queued during timeout")
		}
	})
	resume()
	tp.do(func(d *Doc) { d.ds.inspectSnapshot(true) })
	tp.waitFor("target recovered", func(d *Doc) bool { return d.ds.ipage.insp.snap.Answered })
	tp.do(assertState)
	target.load("data:text/html,<title>Replacement</title>")
	tp.do(func(d *Doc) { d.ds.inspectSnapshot(true) })
	waitText(t, tp, "replacement document", "Replacement")
	tp.do(func(d *Doc) {
		st := d.ds.ipage.insp
		if st.document == document || st.baseline != nil || len(st.watches) != 0 || st.engine.held != nil {
			t.Error("actual navigation retained old document state")
		}
		if got := d.Document().GetElementByID("src").Value(); got != "" {
			t.Errorf("old input carried across navigation: %q", got)
		}
	})
}

func TestInspectSelectionReleasesPreviousDraft(t *testing.T) {
	t.Parallel()
	target := loadPage(t, `<div id=a style="color:red"><div id=b style="color:blue">target</div></div>`)
	a, b := childRef(t, target, "a"), childRef(t, target, "b")
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=element&el="+a)
	waitText(t, tp, "editor", "Inline CSS")
	resume := holdInspectTarget(t, target)
	tp.do(func(d *Doc) {
		d.ds.ipageRun(url.Values{"op": {"inline"}, "ref": {a}, "css": {"color:green"}}, false, nil)
		d.ds.ipageRun(url.Values{"op": {"sel"}, "el": {b}}, false, nil)
	})
	resume()
	tp.waitFor("second element", func(d *Doc) bool {
		e := d.ds.ipage.insp.snap.El
		return e != nil && e.Ref == b
	})
	ipAct(tp, formWith("op", "togglecss"), nil, "decl=0")
	target.waitFor("second declaration disabled", func(d *Doc) bool {
		return strings.HasPrefix(d.Document().GetElementByID("b").GetAttr("style"), inspectOff)
	})
}

func TestInspectSelectExistingDocument(t *testing.T) {
	t.Parallel()
	target := loadPage(t, `<div id="a">target</div>`)
	ref := childRef(t, target, "a")
	host := fakeInspectHost{"t": {page: target.Page}}
	tp := newInspectPage(t, host, "tab=t&view=engine&tool=layout")
	tp.waitFor("layout", func(d *Doc) bool { return d.ds.ipage.insp.snap.Engine != nil })
	tp.do(func(d *Doc) {
		st := d.ds.ipage.insp
		st.engine.held = &inspectTreeView{Frozen: true}
		st.baseline = &inspectMemory{Nodes: 10}
	})
	gen := target.AgentGeneration()
	tp.SelectInspectedElement("other", target.Page, gen, ref)
	tp.SelectInspectedElement("t", target.Page, gen+1, ref)
	tp.do(func(d *Doc) {
		if inspectViewName(d.ds.inspectView()) != "engine" || d.ds.ipage.insp.engine.held == nil {
			t.Error("selection accepted the wrong tab or document")
		}
	})
	tp.SelectInspectedElement("t", target.Page, gen, ref)
	waitText(t, tp, "selected element", "div#a")
	tp.do(func(d *Doc) {
		st := d.ds.ipage.insp
		if st.engine.held != nil || st.baseline == nil || st.baseline.Nodes != 10 {
			t.Error("selection should release the frozen tree and keep the memory baseline")
		}
	})
}

func TestInspectPauseRemainsControllableAfterTimeout(t *testing.T) {
	t.Parallel()
	target := loadPage(t, `<script>function finish() { debugger; window.finished = true; }</script>`)
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=debug")
	waitText(t, tp, "debugger", "Capture up to")
	ipAct(tp, formWith("op", "debug"), nil, "cmd=pause")
	waitText(t, tp, "armed pause", "Breakpoint on debugger;")
	target.Eval("finish()")
	defer target.releaseDebugger()
	waitText(t, tp, "pause after timeout", "Step into")
	tp.do(func(d *Doc) { d.ds.ipage.insp.snap.Answered = false })
	ipAct(tp, formWith("op", "debug"), nil, "cmd=resume")
	wantJS(t, target, "finished", "true")
}

func TestInspectStorageAndApplicationHaveDistinctSnapshots(t *testing.T) {
	t.Parallel()
	target := loadPage(t, `<title>Storage</title><script>localStorage.setItem("key","value")</script>`)
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=storage")
	waitText(t, tp, "storage", "localStorage (1)")
	switchView := func(view, oldLabel string) {
		tp.do(func(d *Doc) {
			d.ds.ipageRun(url.Values{"op": {"view"}, "view": {view}}, false, nil)
			if got := d.Document().GetElementByID("storage").TextContent(); strings.Contains(got, oldLabel) {
				t.Errorf("%s displayed the previous panel: %q", view, got)
			}
		})
	}
	switchView("application", "localStorage")
	waitText(t, tp, "application", "document.cookie")
	switchView("storage", "document.cookie")
	waitText(t, tp, "storage again", "localStorage (1)")
}

func TestInspectHeapIgnoresClearedReply(t *testing.T) {
	t.Parallel()
	target := loadPage(t, `<main>Sample</main>`)
	host := fakeInspectHost{"t": {page: target.Page}}
	tp := newInspectPage(t, host, "tab=t&view=memory")
	waitText(t, tp, "memory", "DOM nodes")
	release := make(chan struct{})
	defer close(release)
	stale := make(chan bool, 1)
	tp.do(func(d *Doc) {
		ds := d.ds
		st := ds.ipage.insp
		act := func(cmd string) {
			ds.p.inspectAction(st, host["t"], url.Values{"op": {"memory"}, "cmd": {cmd}, "view": {"memory"}}, &ipCtx{})
		}
		act("heap")
		act("clear")
		if !target.post("internal-page", func() {
			ds.post("internal-page", func() { stale <- st.heap != nil })
			<-release
		}) {
			t.Error("could not hold the target between the heap requests")
			stale <- false
		}
		act("heap")
		if !st.heapBusy {
			t.Error("second heap request did not start")
		}
	})
	if <-stale {
		t.Error("cleared result became visible before the second walk ran")
	}
}

func TestInspectTreeJumpAfterLayoutChanges(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<div id=box style="background:red">box</div>`)
	ref := childRef(t, target, "box")
	target.do(func(d *Doc) {
		layout := inspectTree(d, false, inspectEngineQuery{ref: ref})
		if layout.Selected == nil || layout.Selected.Other == 0 {
			t.Error("the box has no paint link")
			return
		}
		st := &inspectDoc{}
		st.treeAction(layout, url.Values{"other": {strconv.Itoa(layout.Selected.ID)}})
		before := d.Document().GetElementByID("box")
		n := d.Document().CreateElement("div")
		n.SetAttribute("style", "background:orange;height:20px")
		before.Parent.InsertBefore(n, before)
		d.ds.p.dirty = true
		d.ds.p.renderStep()
		if selected := inspectTree(d, true, st.engine).Selected; selected == nil || selected.Ref != ref {
			t.Errorf("stale link selected %+v, want the original element %s", selected, ref)
		}
	})
}

func TestInspectHighlightModeRepaintsExistingBounds(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<body style="margin:0"><div id=box style="display:flex;width:80px;height:30px"><i id=item style="width:20px"></i></div></body>`)
	ref := childRef(t, target, "box")
	target.do(func(d *Doc) {
		p := d.ds.p
		d.ds.inspectMark = &inspectMark{page: p, ref: ref}
		p.dirty = true
		p.renderStep()
		blue := p.frame.RGBAAt(60, 10)
		d.ds.inspectMark = &inspectMark{page: p, ref: ref, layout: true}
		p.dirty = true
		p.renderStep()
		gap := p.frame.RGBAAt(60, 10)
		if blue == gap {
			t.Errorf("layout highlight still uses the previous mode's color %v", blue)
		}
		d.Document().GetElementByID("item").SetAttribute("style", "width:70px")
		p.renderStep()
		if after := p.frame.RGBAAt(60, 10); after == gap {
			t.Errorf("changed item geometry left the previous gap color %v", gap)
		}
	})
}
