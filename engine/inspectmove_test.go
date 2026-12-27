package engine

import (
	"context"
	"testing"
)

func TestInspectMoveLiveSession(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<script>function add(value) {
  const n = value + 1;
  return n;
}
window.count = 1;</script>`)
	host := fakeInspectHost{"t": {page: target.Page}}
	dock := newInspectPage(t, host, "tab=t&view=sources")
	defer target.releaseDebugger()
	waitText(t, dock, "loaded script", "const n = value + 1")
	inspectArmLine(t, dock, 3, "value >= 1")
	waitText(t, dock, "breakpoint", "value >= 1")
	target.Eval("window.count = add(count)")
	first := inspectWaitForPause(t, dock, 0, 3)
	ipAct(dock, formWith("op", "watch"), map[string]string{"binding": "n"}, "")
	waitText(t, dock, "watch", "n = 2")
	session := target.debugPause.Load()
	tab := newTestPage(t, false, func(c *Config) { c.Inspect = host })
	tab.Navigate("about:inspect?tab=t&view=debug")
	dock.MoveInspectorTo(t.Context(), tab.Page, target.Page, "t", target.AgentGeneration())
	dock.Close()
	if session == nil || target.debugPause.Load() != session || !session.session.IsPaused() {
		t.Fatal("opening the tab released the live pause")
	}
	waitText(t, tab, "moved live watch", "n = 2")
	ipAct(tab, formWith("op", "debug"), nil, "cmd=resume")
	wantJS(t, target, "count", "2")
	target.Eval("window.count = add(count)")
	inspectWaitForPause(t, tab, first, 3)
	waitText(t, tab, "second stop in new tab", "Hits 2")
	waitText(t, tab, "watch updated", "n = 3")
	ipAct(tab, formWith("op", "debug"), nil, "cmd=remove")
	wantJS(t, target, "count", "3")
}

func TestInspectMoveRefused(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<script>window.count = 1;</script>`)
	host := fakeInspectHost{"t": {page: target.Page}}
	dock := newInspectPage(t, host, "tab=t&view=debug")
	other := loadPage(t, "<title>Other target</title>")
	tab := newInspectPage(t, fakeInspectHost{"t": {page: other.Page}}, "tab=t&view=debug")
	defer target.releaseDebugger()
	waitText(t, dock, "inspector", "Capture up to")
	ipAct(dock, formWith("op", "debug"), nil, "cmd=pause")
	waitText(t, dock, "active debugger", "Breakpoint on debugger;")
	generation := target.AgentGeneration()
	dock.MoveInspectorTo(t.Context(), tab.Page, target.Page, "t", generation+1)
	if target.debugPause.Load() == nil {
		t.Fatal("stale move changed the source session")
	}
	dock.MoveInspectorTo(t.Context(), tab.Page, target.Page, "t", generation)
	if target.debugPause.Load() != nil {
		t.Fatal("failed handoff left an orphaned debugger")
	}
	tab.do(func(d *Doc) {
		if d.ds.ipage.insp.debug != nil {
			t.Error("session transferred to a different target")
		}
	})
}

func TestInspectMoveCanceled(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<script>window.count = 1;</script>`)
	host := fakeInspectHost{"t": {page: target.Page}}
	dock := newInspectPage(t, host, "tab=t&view=debug")
	tab := newInspectPage(t, host, "tab=t&view=debug")
	defer target.releaseDebugger()
	waitText(t, dock, "inspector", "Capture up to")
	ipAct(dock, formWith("op", "debug"), nil, "cmd=pause")
	waitText(t, dock, "active debugger", "Breakpoint on debugger;")
	resume := holdInspectTarget(t, tab)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		dock.MoveInspectorTo(ctx, tab.Page, target.Page, "t", target.AgentGeneration())
	}()
	dock.waitFor("move started", func(d *Doc) bool { return d.ds.ipage.insp == nil })
	cancel()
	<-done
	resume()
	if target.debugPause.Load() != nil {
		t.Fatal("canceled move left the debugger armed")
	}
	tab.idle()
	tab.do(func(d *Doc) {
		if d.ds.ipage.insp.debug != nil {
			t.Error("timed out handoff was still delivered")
		}
	})
}
