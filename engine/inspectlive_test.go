package engine

import (
	"net/url"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"browser/js"
)

type inspectStopInterrupt func(any)

func (f inspectStopInterrupt) Interrupt(reason any) { f(reason) }

func TestInspectConsoleTimeBudget(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		p := new(Page)
		p.running.Store(&docState{p: p, gen: 7})
		pause := func(d time.Duration) {
			p.beforeInspectPause()
			time.Sleep(d)
			p.afterInspectPause(d)
		}
		pause(3 * time.Second) // previous pauses must not add to a new command's budget
		ctx, cancel := p.inspectEvalContext(7)
		defer cancel()
		time.Sleep(2 * time.Second)
		pause(4 * time.Second) // one ends before the first deadline
		time.Sleep(time.Second)
		pause(15 * time.Second) // and another straddles it
		synctest.Wait()
		if ctx.Err() != nil {
			t.Fatal("canceled while inspecting a breakpoint")
		}
		time.Sleep(inspectEvalTimeout - 3*time.Second - time.Millisecond)
		if ctx.Err() != nil {
			t.Fatal("lost part of the command's remaining time")
		}
		time.Sleep(time.Millisecond)
		synctest.Wait()
		if ctx.Err() == nil {
			t.Fatal("stepping reset the evaluation budget")
		}

		// An unrelated page's pause cannot extend a pending evaluation.
		previous, stop := p.inspectEvalContext(7)
		defer stop()
		p.running.Store(&docState{p: p, gen: 8})
		p.beforeInspectPause()
		time.Sleep(inspectEvalTimeout)
		synctest.Wait()
		if previous.Err() == nil {
			t.Fatal("later document extended another command's deadline")
		}
		p.afterInspectPause(inspectEvalTimeout)
	})
}

func TestInspectPauseExcludesWaitFromBusy(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		p := new(Page)
		p.markBusy()
		d := &inspectDebug{page: p, live: true}
		d.session.BeforePause = p.beforeInspectPause
		d.session.AfterPause = p.afterInspectPause
		p.debugPause.Store(d)
		rt := js.New()
		rt.StartDebugBreakpoint(&d.session, [32]byte{}, 0)
		defer d.session.Stop()
		time.Sleep(120 * time.Millisecond)
		done := make(chan error, 1)
		go func() {
			_, err := rt.RunScript("pause.js", "debugger; 42")
			done <- err
		}()
		synctest.Wait()
		time.Sleep(6 * time.Second)
		if p.Busy() != 0 || !d.session.Continue("resume") {
			t.Fatal("expected a deliberate pause")
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		time.Sleep(30 * time.Millisecond)
		if elapsed := p.Busy(); elapsed != 150*time.Millisecond {
			t.Errorf("busy time %s includes the pause or lost active work", elapsed)
		}
	})
}

func TestInspectStopPausedScript(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		p := new(Page)
		ds := &docState{p: p}
		p.taskDoc.Store(ds)
		p.markBusy()
		d := &inspectDebug{page: p, live: true}
		p.debugPause.Store(d)
		rt := js.New()
		rt.StartDebugBreakpoint(&d.session, [32]byte{}, 0)
		defer d.session.Stop()
		ds.intr.Store(inspectStopInterrupt(func(reason any) {
			// Even a fully scheduled interpreter must see the interrupt
			// before StopScript lets it execute the next instruction.
			if _, paused := d.session.Paused(); !paused {
				t.Error("debugger was released before the interrupt")
			}
			rt.Interrupt(reason)
		}))
		done := make(chan error, 1)
		go func() {
			_, err := rt.RunScript("pause.js", "debugger; 42")
			done <- err
		}()
		synctest.Wait()
		if _, paused := d.session.Paused(); !paused || p.Busy() != 0 {
			t.Fatal("expected an intentional pause")
		}
		time.Sleep(time.Millisecond)
		p.StopScript()
		if err := <-done; err == nil || p.debugPause.Load() != nil {
			t.Fatal("script was not stopped and detached")
		}
	})
}

func TestInspectLivePause(t *testing.T) {
	t.Parallel()
	target := loadPage(t, `<script>function add(n) {
 let bump = n+1;
 debugger;
 bump++;
 return bump;
 }</script>`)
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=debug")
	waitText(t, tp, "snapshot", "Capture up to")
	action := func(cmd string) { ipAct(tp, formWith("op", "debug"), nil, "cmd="+cmd) }
	action("pause")
	waitText(t, tp, "armed", "Recording enabled")
	target.Eval("window.finished=add(40)")
	defer target.releaseDebugger()
	waitText(t, tp, "paused", "Step into")
	if target.Busy() != 0 {
		t.Error("user pause treated as a hang")
	}
	ipAct(tp, formWith("op", "watch"), map[string]string{"binding": "bump"}, "")
	waitText(t, tp, "watch", "bump = 41")
	action("over")
	waitText(t, tp, "stepped", "bump++")
	action("over")
	waitText(t, tp, "new value", "bump = 42")
	action("resume")
	if got := evalJS(target, "finished"); got != "42" {
		t.Fatal(got)
	}
}

func TestInspectBreakpointOnRepeatedClicks(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<button id="add">Add</button><script>window.count = 0;
function add() {
  window.count++;
}
document.getElementById("add").addEventListener("click", add);</script>`)
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=sources")
	defer target.releaseDebugger()
	waitText(t, tp, "source", "window.count++")
	ipAct(tp, formWith("op", "srcline"), nil, "line=3")
	waitText(t, tp, "line", "Pause on line 3")
	ipAct(tp, formWith("op", "srctrace"), nil, "mode=pause")
	waitText(t, tp, "armed", "Breakpoint on line 3")
	target.click("add")
	waitText(t, tp, "first pause", "Hits 1")
	var old url.Values
	tp.do(func(d *Doc) {
		st := d.ds.ipage.insp
		old = url.Values{"op": {"debug"}, "cmd": {"resume"}, "document": {strconv.FormatUint(st.document, 10)}, "pause": {strconv.FormatUint(st.pauseID, 10)}}
	})
	ipAct(tp, formWith("op", "debug"), nil, "cmd=resume")
	wantJS(t, target, "count", "1")
	target.click("add")
	waitText(t, tp, "second pause", "Hits 2")
	// A delayed activation of the first Resume must not consume this hit.
	tp.do(func(d *Doc) {
		d.ds.ipageRun(old, false, nil)
		st := d.ds.ipage.insp
		if st.pause == nil || st.pause.Hits != 2 {
			t.Error("old action resumed the second hit")
		}
	})
	waitText(t, tp, "still paused", "Remove and resume")
	ipAct(tp, formWith("op", "debug"), nil, "cmd=remove")
	wantJS(t, target, "count", "2")
	waitText(t, tp, "latest step", "2 / 2")
	target.click("add")
	wantJS(t, target, "count", "3")
	if target.debugPause.Load() != nil {
		t.Fatal("remove left a breakpoint installed")
	}

	// The same source action can opt into a single pause.
	ipAct(tp, formWith("op", "debug"), nil, "cmd=source")
	waitText(t, tp, "back to selected line", "Pause on line 3")
	ipAct(tp, formWith("op", "srctrace"), map[string]string{"once": "on"}, "mode=pause")
	waitText(t, tp, "armed once", "Recording enabled")
	target.click("add")
	waitText(t, tp, "one-shot pause", "Step into")
	if strings.Contains(docText(tp), "Remove and resume") {
		t.Fatal("one-shot checkbox ignored")
	}
	actionSource := formWith("op", "debug")
	ipAct(tp, actionSource, nil, "cmd=source")
	waitText(t, tp, "source while paused once", "window.count++")
	tp.do(func(d *Doc) {
		if findForm(d, formWith("op", "srctrace")) != nil {
			t.Error("one-shot pause offered an unavailable recording or breakpoint")
		}
	})
	ipAct(tp, formWith("op", "debugbar"), nil, "cmd=debug")
	ipAct(tp, formWith("op", "debug"), nil, "cmd=resume")
	wantJS(t, target, "count", "4")
	target.click("add")
	wantJS(t, target, "count", "5")
}

func TestInspectBreakpointOnStatements(t *testing.T) {
	t.Parallel()
	target := loadPage(t, `<script>window.count=0; function next(){ debugger; count++ }</script>`)
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=debug")
	defer target.releaseDebugger()
	// The checkbox is visible even before the initial target snapshot
	// enables the Pause button. Wait for the enabled JS controls.
	waitText(t, tp, "script controls ready", "Capture up to")
	action := func(cmd string) { ipAct(tp, formWith("op", "debug"), nil, "cmd="+cmd) }
	action("pause")
	waitText(t, tp, "armed", "Breakpoint on debugger;")
	target.Eval("next(); next()")
	waitText(t, tp, "first", "Hits 1")
	action("resume")
	waitText(t, tp, "second", "Hits 2")
	action("resume")
	wantJS(t, target, "count", "2")
	waitText(t, tp, "waiting for next", "Remove breakpoint")
	action("remove")
	target.Eval("next()")
	wantJS(t, target, "count", "3")
	waitText(t, tp, "removed", "Capture up to")
	action("pause")
	waitText(t, tp, "rearmed", "Breakpoint on debugger;")
	target.Eval("next()")
	waitText(t, tp, "pause in new session", "Hits 1")
	ipAct(tp, formWith("op", "view"), nil, "view=console")
	waitText(t, tp, "pause follows panel", "Look up")
	if d := target.debugPause.Load(); d == nil || d.session.Stopped() {
		t.Fatal("leaving Debugger removed the breakpoint")
	}
	ipAct(tp, formWith("op", "debugbar"), nil, "cmd=resume")
	wantJS(t, target, "count", "4")
	ipAct(tp, formWith("op", "view"), nil, "view=debug")
	waitText(t, tp, "still armed", "Remove breakpoint")
	action("remove")
	if target.debugPause.Load() != nil {
		t.Fatal("remove did not disarm the breakpoint")
	}
}

func TestInspectBreakpointNavigation(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<script>
		addEventListener("pagehide", function () { debugger; });
	</script>`)
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=debug")
	defer target.releaseDebugger()
	waitText(t, tp, "script controls ready", "Capture up to")
	ipAct(tp, formWith("op", "debug"), nil, "cmd=pause")
	waitText(t, tp, "armed", "Breakpoint on debugger;")
	// No call to Page.Navigate. The commit must release the breakpoint
	// before even the outgoing document's pagehide callback.
	target.Eval("location.href = '/p?again'")
	target.waitFor("new document", func(d *Doc) bool {
		return d.ds.url.RawQuery == "again" && d.ds.loadFired
	})
	waitText(t, tp, "no breakpoint on new document", "Capture up to")
	if target.debugPause.Load() != nil {
		t.Fatal("breakpoint survived a new document")
	}
}

func TestInspectProfile(t *testing.T) {
	t.Parallel()
	target := loadPage(t, "<title>Profile target</title>")
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=performance")
	waitText(t, tp, "profiler", "Profile target")
	act := func(cmd string) { ipAct(tp, formWith("op", "profile"), nil, "cmd="+cmd) }
	act("record")
	waitText(t, tp, "recording", "Stop")
	target.Eval("document.body.style.color='blue';document.body.offsetWidth")
	waitText(t, tp, "script duration", "script")
	act("stop")
	if !strings.Contains(docText(tp), "ms") {
		t.Fatal(docText(tp))
	}
	act("clear")
	if strings.Contains(docText(tp), "script") {
		t.Fatal("did not clear")
	}
}

func TestInspectProfileDurations(t *testing.T) {
	t.Parallel()
	data := (&inspectDoc{}).inspectPerformance(inspectSnap{Spans: []inspectSpan{
		{name: "render", duration: 20 * time.Millisecond},
		{name: "paint", at: 10 * time.Millisecond, duration: 5 * time.Millisecond, depth: 1},
	}})
	if len(data.Tracks) != 2 || len(data.Tracks[1]) != 1 || data.Phases[1].Left != "50.000" || data.Phases[1].Width != "25.000" || !data.Phases[0].Slow {
		t.Fatal(data)
	}
}

func TestInspectPauseOnLineAndDetach(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<script>window.ready=true</script><script>function compute(value) {
 return value * 2;
 }</script>`)
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=sources")
	waitText(t, tp, "source", "window.ready=true")
	ipChange(tp, formWith("op", "srcfile"), "script", "2")
	waitText(t, tp, "selected script", "function compute")
	ipAct(tp, formWith("op", "srcline"), nil, "line=2")
	waitText(t, tp, "selected line", "Pause on line 2")
	ipAct(tp, formWith("op", "srctrace"), nil, "mode=pause")
	waitText(t, tp, "armed", "Recording enabled")
	target.Eval("window.finished=compute(6)")
	defer target.releaseDebugger()
	waitText(t, tp, "live line", "Step into")
	if !strings.Contains(docText(tp), "value * 2") {
		t.Fatal(docText(tp))
	}
	tp.load("about:blank")
	if got := evalJS(target, "finished"); got != "12" {
		t.Fatal(got)
	}
}
