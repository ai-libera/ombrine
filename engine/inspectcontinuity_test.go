package engine

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Exercise the actual internal channel. An input may be stale even while
// the second pause is at the same line of the same script.
func inspectArmLine(t *testing.T, tp *testPage, line int, condition string) {
	t.Helper()
	ipAct(tp, formWith("op", "srcline"), nil, "line="+strconv.Itoa(line))
	waitText(t, tp, "selected source line", fmt.Sprintf("Pause on line %d", line))
	ipAct(tp, formWith("op", "srctrace"), map[string]string{"condition": condition}, "mode=pause")
}

func inspectWaitForPause(t *testing.T, tp *testPage, after uint64, line int) uint64 {
	t.Helper()
	var id uint64
	tp.waitFor("new debugger pause", func(d *Doc) bool {
		st := d.ds.ipage.insp
		if st.pause == nil || st.pauseID <= after {
			return false
		}
		id = st.pauseID
		if st.pause.Line != line {
			t.Errorf("paused on line %d, want %d", st.pause.Line, line)
		}
		return true
	})
	return id
}

// Back can restore the same docState before a single inspector poll
// observes the intervening navigation. A recording and queued actions
// belong to the previous visit, even though the JavaScript heap survived.
func TestInspectBackBeforeRefresh(t *testing.T) {
	t.Parallel()
	server := newBFServer(t, bfPages(`<script>window.count = 0</script>`))
	target := newWebPage(t, func(c *Config) { c.Inspect = fakeInspectHost{} })
	target.load(server.URL + "/a")
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=performance")
	waitText(t, tp, "performance panel", "Record with JS samples")
	ipAct(tp, formWith("op", "profile"), nil, "cmd=sample")
	waitText(t, tp, "first recording", "Stop")
	var prior inspectSnap
	var doc uint64
	tp.waitFor("hold inspector refresh", func(d *Doc) bool {
		st := d.ds.ipage.insp
		if st.snapBusy || !st.snap.Profiling || !st.snap.Sampled {
			return false
		}
		prior, doc = st.snap, st.document
		st.snapBusy = true
		return true
	})
	target.load(server.URL + "/b")
	target.goBackTo("/a")
	if server.hit("/a") != 1 || target.running.Load().gen != prior.gen {
		t.Fatal("did not restore the cached document")
	}
	if prior.currentDocument() || target.inspectProfiler.Load() != nil {
		t.Error("restoration retained the old inspector view or recorder")
	}
	if result := target.evalResultForDocument(t.Context(), "count++", nil, 1024, prior.gen, prior.inspectEpoch); result.err == nil {
		t.Error("old evaluation ran after page restoration")
	}
	wantJS(t, target, "count", "0")
	tp.do(func(d *Doc) {
		d.ds.ipage.insp.snapBusy = false
		d.ds.inspectSnapshot(false)
	})
	tp.waitFor("new inspector visit", func(d *Doc) bool {
		st := d.ds.ipage.insp
		return st.document != doc && st.profile == nil && st.snap.currentDocument()
	})
	waitText(t, tp, "performance panel reset", "Record with JS samples")
	ipAct(tp, formWith("op", "profile"), nil, "cmd=sample")
	waitText(t, tp, "new recording", "Stop")
	ipAct(tp, formWith("op", "profile"), nil, "cmd=stop")
	waitText(t, tp, "recording stopped", "Record now")
}

func TestInspectReloadFirstScript(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<script>window.count = 0;
window.count++;
window.done = true;</script>`)
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=sources")
	defer target.releaseDebugger()
	waitText(t, tp, "initial script", "window.count++")
	inspectArmLine(t, tp, 2, "")
	waitText(t, tp, "armed", "Breakpoint on line 2")
	var initial uint64
	tp.do(func(d *Doc) { initial = d.ds.ipage.insp.document })
	target.Reload()
	id := inspectWaitForPause(t, tp, 0, 2)
	var stale url.Values
	tp.do(func(d *Doc) {
		st := d.ds.ipage.insp
		if st.document <= initial || !st.snap.currentDocument() || st.pause.Hits != 1 || len(st.snap.Sources) != 1 {
			t.Errorf("missing early snapshot, document %d, hit %d, sources %d", st.document, st.pause.Hits, len(st.snap.Sources))
		}
		stale = url.Values{"op": {"debug"}, "cmd": {"resume"}, "document": {strconv.FormatUint(st.document, 10)}, "pause": {strconv.FormatUint(id, 10)}}
	})
	ipAct(tp, formWith("op", "debug"), nil, "cmd=source")
	waitText(t, tp, "early source", "Update breakpoint on line 2")
	// The first document hasn't even finished parsing. A second reload
	// should still rebind before its first script, with a fresh VM.
	target.Reload()
	inspectWaitForPause(t, tp, id, 2)
	tp.do(func(d *Doc) {
		d.ds.ipageRun(stale, false, nil)
		st := d.ds.ipage.insp
		if st.pause == nil || st.pause.Hits != 1 || st.pause.Sequence != 1 || st.document <= initial+1 {
			t.Error("second reload lost its pause or inherited old state")
		}
	})
	ipAct(tp, formWith("op", "debugbar"), nil, "cmd=resume")
	target.waitFor("parse completes after resume", func(d *Doc) bool { return d.ds.loadFired })
	wantJS(t, target, "done && count", "1")
	ipAct(tp, formWith("op", "view"), nil, "view=debug")
	waitText(t, tp, "breakpoint preserved after Resume", "Breakpoint on line 2")
	ipAct(tp, formWith("op", "debug"), nil, "cmd=remove")
}

func TestInspectMultipleBreakpointsAndFrameLookup(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<script>function inner(value) {
  let n = value + 1;
  return n;
}
function outer(ink, start) {
  const title = ink + start;
  const result = inner(start);
  return result + 1;
}
window.answer = 0;</script>`)
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=sources")
	defer target.releaseDebugger()
	waitText(t, tp, "nested functions", "let n = value + 1")
	inspectArmLine(t, tp, 3, "value >= 7")
	waitText(t, tp, "bound condition", "value >= 7")
	target.Eval(`outer("red", 2); window.answer = outer("blue", 7)`)
	id := inspectWaitForPause(t, tp, 0, 3)
	ipAct(tp, formWith("op", "watch"), map[string]string{"binding": "n"}, "")
	ipAct(tp, formWith("op", "watch"), map[string]string{"binding": "value"}, "")
	waitText(t, tp, "watched local", "n = 8")
	waitText(t, tp, "watched argument", "value = 7")
	ipAct(tp, formWith("forget", "n"), nil, "forget=n")
	if strings.Contains(docText(tp), "n = 8") {
		t.Error("watch was not removed")
	}
	ipAct(tp, formWith("op", "frame"), nil, "pick=1")
	waitText(t, tp, "caller selected", "const result = inner(start)")
	waitText(t, tp, "watch evaluated in caller", "value = —")
	ipAct(tp, formWith("op", "view"), nil, "view=console")
	waitText(t, tp, "paused console", "Look up")
	ipAct(tp, formWith("op", "local"), map[string]string{"local": "title"}, "")
	waitText(t, tp, "caller value", `"blue7"`)
	ipAct(tp, formWith("op", "local"), map[string]string{"local": "answer = 99"}, "")
	waitText(t, tp, "only simple names", "No preview for this name")
	var stale url.Values
	tp.do(func(d *Doc) {
		st := d.ds.ipage.insp
		if d.Document().GetElementByID("src") != nil || st.pending != 0 || len(st.evals) != 2 || !st.evals[1].Err {
			t.Error("paused console allowed evaluation")
		}
		stale = url.Values{"op": {"local"}, "local": {"answer = 100"}, "frame": {"1"},
			"document": {strconv.FormatUint(st.document, 10)}, "pause": {strconv.FormatUint(id, 10)}}
	})
	ipAct(tp, formWith("op", "debugbar"), nil, "cmd=debug")
	ipAct(tp, formWith("op", "debug"), nil, "cmd=source")
	waitText(t, tp, "caller source", "Pause on line 7")
	// Edit the active set on the parked interpreter, then drop the first
	// point. The current pause must remain controllable.
	inspectArmLine(t, tp, 8, `ink === "blue"`)
	waitText(t, tp, "separate breakpoints", "Breakpoints · 2")
	ipAct(tp, allOf(formWith("op", "point"), formWith("point", "0")), nil, "cmd=drop")
	waitText(t, tp, "remaining point", "Breakpoint on line 8")
	ipAct(tp, formWith("op", "debug"), nil, "cmd=resume")
	inspectWaitForPause(t, tp, id, 8)
	waitText(t, tp, "fresh frame", "Remove and resume")
	ipAct(tp, formWith("op", "debug"), nil, "cmd=remove")
	wantJS(t, target, "answer", "9")
	ipAct(tp, formWith("op", "view"), nil, "view=console")
	waitText(t, tp, "ordinary console", "Code typed here runs in")
	tp.do(func(d *Doc) {
		d.ds.ipageRun(stale, false, nil)
		st := d.ds.ipage.insp
		if st.pending != 0 || len(st.evals) != 2 || d.Document().GetElementByID("src").Value() != "" {
			t.Error("paused name lookup survived Resume as a command")
		}
	})
	wantJS(t, target, "answer", "9")
}

func TestInspectReloadRequiresSameScriptAndDocument(t *testing.T) {
	t.Parallel()
	var version atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("Cache-Control", "no-store")
		v := version.Load()
		if v == 2 && r.URL.Path == "/page" {
			http.Redirect(w, r, "/other", http.StatusFound)
			return
		}
		fmt.Fprintf(w, `<!doctype html><title>Edition %d</title><script>window.count = %d;
window.count++;</script>`, v, v%2)
	}))
	t.Cleanup(server.Close)
	target := newWebPage(t, func(c *Config) { c.Inspect = fakeInspectHost{} })
	target.load(server.URL + "/page")
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=sources")
	defer target.releaseDebugger()
	waitText(t, tp, "original source", "window.count++")
	inspectArmLine(t, tp, 2, "")
	waitText(t, tp, "armed", "Breakpoint on line 2")

	version.Store(1)
	target.Reload()
	waitText(t, tp, "changed code is pending", "Waiting for a matching script")
	wantJS(t, target, "count", "2")
	version.Store(0)
	target.Reload()
	inspectWaitForPause(t, tp, 0, 2)
	ipAct(tp, formWith("op", "debug"), nil, "cmd=resume")
	wantJS(t, target, "count", "1")
	version.Store(2)
	target.Reload()
	waitText(t, tp, "redirect destination", "Edition 2")
	waitText(t, tp, "redirect releases the session", "Capture up to")
	if target.debugPause.Load() != nil {
		t.Error("redirect carried breakpoint definitions")
	}
}

func TestInspectReloadFromScriptDoesNotRearm(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<script>window.statusText = "running";
window.statusText = "complete"</script>`)
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=sources")
	defer target.releaseDebugger()
	waitText(t, tp, "original source", "window.statusText")
	inspectArmLine(t, tp, 2, "")
	waitText(t, tp, "armed", "Breakpoint on line 2")
	gen := target.running.Load().gen
	target.Eval("location.reload()")
	target.waitFor("script reload", func(d *Doc) bool { return d.ds.gen != gen && d.ds.loadFired })
	waitText(t, tp, "script reload releases the session", "Capture up to")
	if target.debugPause.Load() != nil {
		t.Error("script reload carried breakpoint definitions")
	}
}

func TestInspectExceptionAndMarker(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<script>function run(){
  try {
    throw new Error("Sample error");
  } catch (e) {
    debugger;
    window.answer = e.message;
  }
}</script>`)
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=debug")
	defer target.releaseDebugger()
	waitText(t, tp, "debugger", "Capture up to")
	act := func(cmd string) { ipAct(tp, formWith("op", "debug"), nil, "cmd="+cmd) }
	act("exception")
	waitText(t, tp, "exception breakpoint", "Recording enabled")
	var previous url.Values
	tp.do(func(d *Doc) {
		st := d.ds.ipage.insp
		previous = url.Values{"op": {"debug"}, "cmd": {"remove"}, "document": {strconv.FormatUint(st.document, 10)},
			"revision": {strconv.FormatUint(st.pointRevision, 10)}}
	})
	act("pause")
	waitText(t, tp, "exception and marker", "Breakpoints · 2")
	tp.do(func(d *Doc) {
		d.ds.ipageRun(previous, false, nil)
		if len(d.ds.ipage.insp.points) != 2 {
			t.Error("delayed removal erased newly added breakpoints")
		}
	})
	target.Eval("run()")
	id := inspectWaitForPause(t, tp, 0, 3)
	waitText(t, tp, "exception reason", "Exception ·")
	waitText(t, tp, "exception preview", "Sample error")
	act("resume")
	inspectWaitForPause(t, tp, id, 5)
	act("remove")
	wantJS(t, target, "answer", `"Sample error"`)
	if target.debugPause.Load() != nil {
		t.Error("remove all left a breakpoint")
	}
}

func TestInspectBreakpointEditAndDropInSources(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<script>window.count = 0;
function add(n) {
  window.count += n;
}</script>`)
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=sources")
	defer target.releaseDebugger()
	waitText(t, tp, "source", "count += n")
	inspectArmLine(t, tp, 3, "n < 10")
	waitText(t, tp, "first version", "Breakpoint on line 3")
	ipAct(tp, formWith("op", "point"), nil, "cmd=show")
	waitText(t, tp, "source removal offered", "Remove breakpoint")
	waitText(t, tp, "edit existing condition", "Update breakpoint on line 3")
	var old url.Values
	tp.do(func(d *Doc) {
		st := d.ds.ipage.insp
		old = url.Values{"op": {"srctrace"}, "mode": {"drop"}, "script": {"1"}, "line": {"3"}, "generatedLine": {"3"},
			"revision": {strconv.FormatUint(st.pointRevision, 10)}, "document": {strconv.FormatUint(st.document, 10)}}
	})
	ipAct(tp, formWith("op", "srctrace"), map[string]string{"condition": "n >= 10"}, "mode=pause")
	waitText(t, tp, "updated condition", "n >= 10")
	ipAct(tp, formWith("op", "point"), nil, "cmd=show")
	waitText(t, tp, "new selection", "Remove breakpoint")
	tp.do(func(d *Doc) {
		d.ds.ipageRun(old, false, nil)
		st := d.ds.ipage.insp
		if len(st.points) != 1 || st.points[0].Condition != "n >= 10" {
			t.Error("old removal applied to a different revision")
		}
	})
	visits := target.inspectEpoch.Load()
	gen := target.running.Load().gen
	target.Eval("add(2); add(11)")
	inspectWaitForPause(t, tp, 0, 3)
	waitText(t, tp, "last point in Sources", "Remove and resume")
	ipAct(tp, formWith("op", "srctrace"), nil, "mode=drop")
	wantJS(t, target, "count", "13")
	if d := target.debugPause.Load(); d != nil {
		t.Error("breakpoint removal left the interpreter armed")
	}
	// A console task racing with this pause cannot execute after it, even
	// when the old command refers to precisely the same document.
	if r := target.evalResultForDocument(t.Context(), "count = 100", nil, 1024, gen, visits); r.err == nil {
		t.Error("stale console task was accepted")
	}
	wantJS(t, target, "count", "13")
}

func TestInspectReloadCannotOutliveInspector(t *testing.T) {
	t.Parallel()
	testInspectReloadHandoff(t, "detach")
}

func TestInspectReloadSupersedesReload(t *testing.T) {
	t.Parallel()
	testInspectReloadHandoff(t, "reload")
}

func TestInspectReloadStoppedDuringFetch(t *testing.T) {
	t.Parallel()
	testInspectReloadHandoff(t, "stop")
}

func testInspectReloadHandoff(t *testing.T, action string) {
	t.Helper()
	// Hold the second response while the browser processes a new action.
	request := make(chan struct{})
	unblock := make(chan struct{})
	var seen atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/p" {
			http.NotFound(w, r)
			return
		}
		if seen.Add(1) == 2 {
			close(request)
			select {
			case <-unblock:
			case <-r.Context().Done():
				return
			}
		}
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("Cache-Control", "no-store")
		fmt.Fprint(w, `<script>function increment(){
window.count++;
}
window.count=1;increment();</script>`)
	}))
	t.Cleanup(server.Close)
	target := newWebPage(t, func(c *Config) { c.Inspect = fakeInspectHost{} })
	target.load(server.URL + "/p")
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=sources")
	defer target.releaseDebugger()
	waitText(t, tp, "initial script", "window.count++")
	inspectArmLine(t, tp, 2, "")
	waitText(t, tp, "armed", "Breakpoint on line 2")
	gen := target.running.Load().gen
	target.Reload()
	select {
	case <-request:
	case <-time.After(testTimeout):
		close(unblock)
		t.Fatal("reload did not start")
	}
	switch action {
	case "stop":
		defer close(unblock)
		target.Stop()
		target.idle()
		if target.running.Load().gen != gen || target.debugPause.Load() == nil {
			t.Fatal("stopped reload did not rearm the original document")
		}
		target.Eval("increment()")
		inspectWaitForPause(t, tp, 0, 2)
		ipAct(tp, formWith("op", "debug"), nil, "cmd=remove")
		wantJS(t, target, "count", "3")
		return
	case "reload":
		defer close(unblock)
		target.Reload()
		inspectWaitForPause(t, tp, 0, 2)
		ipAct(tp, formWith("op", "debug"), nil, "cmd=remove")
		wantJS(t, target, "count", "2")
		return
	}
	tp.load("about:blank")
	close(unblock)
	target.waitFor("reloaded without an inspector", func(d *Doc) bool { return d.ds.gen != gen && d.ds.loadFired })
	wantJS(t, target, "count", "2")
	if target.debugPause.Load() != nil {
		t.Fatal("closed inspector rearmed during reload")
	}
}

func TestInspectReloadDuringCommit(t *testing.T) {
	t.Parallel()
	// OnURL runs during install, once the new generation is visible but
	// before the first script. Only the final load should stop on line 2.
	var active atomic.Pointer[Page]
	var original atomic.Pointer[docState]
	var intermediate atomic.Uint64
	server := newServer(t, map[string]string{"/p": `<script>window.count = 1;
window.count++;</script>`})
	target := newWebPage(t, func(c *Config) {
		c.Inspect = fakeInspectHost{}
		c.OnURL = func(string) {
			if p := active.Load(); p != nil && p.running.Load() != original.Load() && intermediate.CompareAndSwap(0, p.running.Load().gen) {
				p.Reload()
			}
		}
	})
	target.load(server.URL + "/p")
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=sources")
	defer target.releaseDebugger()
	waitText(t, tp, "loaded script", "window.count++")
	inspectArmLine(t, tp, 2, "")
	waitText(t, tp, "armed", "Breakpoint on line 2")
	original.Store(target.running.Load())
	initial := original.Load().gen
	active.Store(target.Page)
	target.Reload()
	inspectWaitForPause(t, tp, 0, 2)
	if mid, final := intermediate.Load(), target.running.Load().gen; mid == 0 || mid == initial || mid == final || final == initial {
		t.Errorf("unexpected generations %d, %d, %d", initial, mid, final)
	}
	ipAct(tp, formWith("op", "debug"), nil, "cmd=remove")
	wantJS(t, target, "count", "2")
}

func TestInspectReloadCanceled(t *testing.T) {
	t.Parallel()
	server := newServer(t, map[string]string{"/p": `<button id="activate">Activate</button>
<script>window.onbeforeunload = () => "stay?";
function run(){
  window.called = true;
}</script>`})
	rec := &dialogRecorder{answer: func(DialogRequest) DialogResult { return DialogResult{OK: false} }}
	target := newWebPage(t, rec.config, func(c *Config) { c.Inspect = fakeInspectHost{} })
	target.load(server.URL + "/p")
	target.click("activate")
	target.idle()
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=sources")
	defer target.releaseDebugger()
	waitText(t, tp, "loaded script", "window.called")
	inspectArmLine(t, tp, 3, "")
	waitText(t, tp, "armed", "Breakpoint on line 3")
	doc := target.running.Load()
	target.Reload()
	target.idle()
	if len(rec.list()) != 1 || doc != target.running.Load() {
		t.Fatal("expected to stay on the original document")
	}
	target.Eval("run()")
	inspectWaitForPause(t, tp, 0, 3)
	ipAct(tp, formWith("op", "debug"), nil, "cmd=remove")
	wantJS(t, target, "called", "true")
}

func TestInspectConsoleDraftDuringPause(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<script>window.count=1;
function run(){
  debugger;
  window.count++;
}</script>`)
	tab := &fakeInspect{page: target.Page}
	for i := range 40 {
		tab.log("info", fmt.Sprintf("Line %d", i), false)
	}
	tp := newInspectPage(t, fakeInspectHost{"t": tab}, "tab=t&view=debug")
	defer target.releaseDebugger()
	waitText(t, tp, "debugger", "Capture up to")
	ipAct(tp, formWith("op", "debug"), nil, "cmd=pause")
	waitText(t, tp, "armed", "Breakpoint on debugger;")
	ipAct(tp, formWith("op", "view"), nil, "view=console")
	waitText(t, tp, "console", "Line 39")
	const draft = `window.count = "<i>test & 'quotes'</i>"`
	var pending url.Values
	tp.do(func(d *Doc) {
		st := d.ds.ipage.insp
		pending = url.Values{"op": {"eval"}, "document": {strconv.FormatUint(st.document, 10)},
			"visits": {strconv.FormatUint(st.snap.inspectEpoch, 10)}, "src": {draft}}
		d.Document().GetElementByID("src").SetValue(draft)
		d.ds.scrollTo(0, 500)
		if d.ds.scrollY == 0 {
			t.Error("test log did not scroll")
		}
	})
	target.Eval("run()")
	inspectWaitForPause(t, tp, 0, 3)
	tp.do(func(d *Doc) {
		if d.ds.scrollY != 0 || d.Document().GetElementByID("src") != nil {
			t.Error("pause controls were not revealed or ordinary eval still available")
		}
	})
	ipAct(tp, formWith("op", "debugbar"), nil, "cmd=resume")
	waitText(t, tp, "console resumed", "Code typed here runs in")
	tp.do(func(d *Doc) {
		d.ds.ipageRun(pending, false, nil)
		if got := d.Document().GetElementByID("src").Value(); got != draft || d.ds.ipage.insp.evalSeq != 0 {
			t.Errorf("draft was lost or submitted after resume: %q", got)
		}
	})
	ipAct(tp, formWith("op", "view"), nil, "view=network")
	if strings.Contains(tp.url(), "count") {
		t.Error("unsent command entered inspector history")
	}
	ipAct(tp, formWith("op", "view"), nil, "view=console")
	tp.do(func(d *Doc) {
		if got := d.Document().GetElementByID("src").Value(); got != draft {
			t.Errorf("draft lost on view switch: %q", got)
		}
	})
	wantJS(t, target, "count", "2")
	ipAct(tp, formWith("op", "eval"), map[string]string{"src": "count + 1"}, "")
	waitText(t, tp, "submitted result", "‹ 3")
	tp.do(func(d *Doc) {
		if got := d.Document().GetElementByID("src").Value(); got != "" {
			t.Errorf("submitted draft returned: %q", got)
		}
	})
}
