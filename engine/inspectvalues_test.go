package engine

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"browser/dom"
)

type inspectValuesRecorder struct {
	agentRec
	target *fakeInspect
}

func (r *inspectValuesRecorder) InspectConsole(p *Page, level, msg string, details *InspectConsoleDetails) {
	f := r.target
	f.mu.Lock()
	defer f.mu.Unlock()
	if p == f.page {
		f.seq++
		f.console = append(f.console, InspectConsoleEntry{Seq: f.seq, Level: level, Text: msg, Time: time.Now(), Details: details})
	}
}

func inspectTreeToggle(t *testing.T, tp *testPage, key string) {
	t.Helper()
	pred := allOf(formWith("op", "objects"), formWith("toggle", key))
	tp.waitFor("object disclosure "+key, func(d *Doc) bool { return findForm(d, pred) != nil })
	ipAct(tp, pred, nil, "toggle="+key)
}

func inspectTreeText(t *testing.T, tp *testPage, key string) string {
	t.Helper()
	var text string
	tp.do(func(d *Doc) {
		if f := findForm(d, formWith("toggle", key)); f != nil {
			text = f.TextContent()
		}
	})
	return text
}

func TestInspectConsoleObjectSnapshot(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<script>window.reads = 0;
function report(){
  let ink = {layout:{cropped:false}, get hidden(){ reads++; return 42 }, note:"<i>saved</i>"};
  console.log("Added", ink);
  ink.layout.cropped = true;
}</script>`)
	tab := &fakeInspect{page: target.Page}
	target.SetAgentObserver(&inspectValuesRecorder{target: tab})
	tp := newInspectPage(t, fakeInspectHost{"t": tab}, "tab=t")
	waitText(t, tp, "ready", "Code typed here runs in")
	target.Eval("report()")
	inspectTreeToggle(t, tp, "c1.0")
	if got := inspectTreeText(t, tp, "c1.0"); !strings.Contains(got, "layout") || !strings.Contains(got, "[Accessor]") || strings.Contains(got, "cropped") {
		t.Fatalf("first level %q", got)
	}
	inspectTreeToggle(t, tp, "c1.0.0")
	if got := inspectTreeText(t, tp, "c1.0"); !strings.Contains(got, "cropped · false") || !strings.Contains(got, "<i>saved</i>") {
		t.Fatalf("nested snapshot %q", got)
	}
	if hasElement(tp, func(n *dom.Node) bool { return n.IsHTMLElement("i") }) {
		t.Error("object value became inspector markup")
	}
	wantJS(t, target, "reads", "0")
	ipAct(tp, formWith("entry", "c1"), nil, "entry=c1")
	waitText(t, tp, "console call site", "Pause on line 4")
	ipAct(tp, formWith("op", "view"), nil, "view=console")
	if got := inspectTreeText(t, tp, "c1.0"); !strings.Contains(got, "cropped · false") {
		t.Errorf("expansion lost on view switch %q", got)
	}
	// The fake log deliberately retains details after navigation. The
	// inspector must independently constrain them to the logging document.
	target.load("data:text/html,<title>Replacement</title>")
	waitText(t, tp, "new page", "Replacement")
	tp.do(func(d *Doc) {
		if findForm(d, formWith("op", "objects")) != nil || len(d.ds.ipage.insp.values.open) != 0 {
			t.Error("old details were carried across navigation")
		}
	})
}

func TestInspectConsoleEvalObjectPromise(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<script>let reads=0;
const receipt={batch:{approved:true}, get additional(){reads++;}, toJSON(){reads++;}};
const receiptPromise=Promise.resolve(receipt);
Object.defineProperty(receiptPromise, "then", {get(){reads++;}});
</script>`)
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t")
	waitText(t, tp, "ready", "Code typed here runs in")
	for i, src := range []string{"receipt", "receiptPromise", "new Promise(resolve => setTimeout(() => resolve(receipt), 20))"} {
		ipAct(tp, formWith("op", "eval"), map[string]string{"src": src}, "")
		key := fmt.Sprintf("v%d.0", i+1)
		inspectTreeToggle(t, tp, key)
		inspectTreeToggle(t, tp, key+".0")
		if text := inspectTreeText(t, tp, key); !strings.Contains(text, "approved · true") || !strings.Contains(text, "[Accessor]") {
			t.Fatalf("evaluation %q result %q", src, text)
		}
	}
	wantJS(t, target, "reads", "0")
}

func TestInspectConsoleThrownObject(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<script>let reads = 0;
const reason = new Error("display only");
reason.stack = "Error with a saved description";
reason.toString = () => { reads++; return "converted"; };
</script>`)
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t")
	waitText(t, tp, "ready", "Code typed here runs in")
	ipAct(tp, formWith("op", "eval"), map[string]string{"src": "throw reason"}, "")
	waitText(t, tp, "captured exception", "Error with a saved description")
	ipAct(tp, formWith("op", "eval"), map[string]string{"src": "Promise.reject(reason)"}, "")
	waitText(t, tp, "captured rejection", "Uncaught (in promise) Error with a saved description")
	wantJS(t, target, "reads", "0")
}

func TestInspectPausedObjects(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<script>function add(ink){
  const item = {layout:{cropped:false}, ink};
  debugger;
  return item;
}</script>`)
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=debug")
	defer target.releaseDebugger()
	waitText(t, tp, "debugger", "Capture up to")
	ipAct(tp, formWith("op", "debug"), nil, "cmd=pause")
	waitText(t, tp, "armed", "Breakpoint on debugger;")
	target.Eval(`window.result = add("blue")`)
	inspectWaitForPause(t, tp, 0, 3)
	var local string
	tp.do(func(d *Doc) {
		for i, v := range d.ds.ipage.insp.pause.Locals {
			if v.Name == "item" {
				local = fmt.Sprintf("d1.0.l%d.0", i)
			}
		}
	})
	if local == "" {
		t.Fatal("missing local")
	}
	inspectTreeToggle(t, tp, local)
	inspectTreeToggle(t, tp, local+".0")
	waitText(t, tp, "local property", "cropped · false")
	ipAct(tp, formWith("op", "watch"), map[string]string{"binding": "item"}, "")
	inspectTreeToggle(t, tp, "d1.0.w0.0")
	if text := inspectTreeText(t, tp, "d1.0.w0.0"); !strings.Contains(text, "layout") {
		t.Errorf("watch %q", text)
	}
	ipAct(tp, formWith("op", "view"), nil, "view=console")
	ipAct(tp, formWith("op", "local"), map[string]string{"local": "item"}, "")
	inspectTreeToggle(t, tp, "v1.0")
	inspectTreeToggle(t, tp, "v1.0.0")
	waitText(t, tp, "copied local property", "cropped · false")
	ipAct(tp, formWith("op", "debugbar"), nil, "cmd=resume")
	wantJS(t, target, "result.ink", `"blue"`)
}
