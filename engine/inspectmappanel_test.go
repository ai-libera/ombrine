package engine

import (
	"encoding/base64"
	"slices"
	"strings"
	"testing"
	"time"

	"browser/dom"
)

func TestInspectMapRequiresActivation(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, "<script>window.count=1;window.count++;</script>")
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=sources&op=srcmap&mapCommand=pretty&script=1&document=1")
	waitText(t, tp, "unformatted source", "Pretty-print")
	tp.do(func(d *Doc) {
		f := findForm(d, formWith("op", "srcmap"))
		if f == nil {
			t.Error("missing map form")
			return
		}
		pastInputDelay(d)
		d.ds.lastActivation = time.Time{}
		for _, el := range f.FormElements() {
			if isSubmitButton(el) && el.GetAttr("name") == "mapCommand" {
				d.ds.submitForm(f, el, false)
			}
		}
	})
	tp.idle()
	tp.do(func(d *Doc) {
		s := d.ds.ipage.insp.source
		if s.pretty != nil || s.mapEditing || d.ds.scripting {
			t.Error("source action accepted without activation")
		}
	})
	wantJS(t, target, "count", "2")
}

func TestInspectMapPastedBreakpoint(t *testing.T) {
	t.Parallel()
	server := newServer(t, map[string]string{
		"/":          `<!doctype html><script src="/bundle.js"></script>`,
		"/bundle.js": inspectMapSampleJS + "\n//# sourceMappingURL=./bundle.js.map",
	})
	target := newWebPage(t, func(c *Config) { c.Inspect = fakeInspectHost{} })
	target.load(server.URL + "/")
	requests := server.requests()
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=sources")
	defer target.releaseDebugger()
	waitText(t, tp, "map reference", "Map reference")
	if strings.Contains(docText(tp), "press.ts") {
		t.Fatal("external map attached without input")
	}
	ipAct(tp, formWith("op", "srcmap"), nil, "mapCommand=edit")
	waitText(t, tp, "editor", "Paste a version 3")
	ipAct(tp, formWith("op", "srcmap"), map[string]string{"mapJSON": inspectMapSample}, "mapCommand=apply")
	waitText(t, tp, "original selected", "Pause on line 7")
	if !strings.Contains(docText(tp), "press.ts") || !strings.Contains(docText(tp), "index: number") {
		t.Fatal("original file not displayed")
	}
	ipAct(tp, formWith("op", "srcline"), nil, "line=1")
	waitText(t, tp, "type declaration", "No generated code is mapped")
	tp.do(func(d *Doc) {
		if findForm(d, formWith("op", "srctrace")) != nil {
			t.Error("unmapped line offered a breakpoint")
		}
		if strings.Contains(d.ds.url.String(), "mapJSON") || strings.Contains(d.ds.url.String(), "press.ts") {
			t.Error("source map leaked into history")
		}
	})
	ipAct(tp, formWith("op", "srcsearch"), map[string]string{"term": "const ink: string"}, "")
	ipAct(tp, formWith("op", "srcmatch"), nil, "match=0")
	waitText(t, tp, "mapped line", "Pause on line 9")
	if !strings.Contains(docText(tp), "Line 3") {
		t.Fatal("generated line not identified")
	}
	ipAct(tp, formWith("op", "srctrace"), nil, "mode=pause")
	waitText(t, tp, "armed at original line", "Breakpoint on line 9")
	waitText(t, tp, "corresponding generated line", "bundle.js · 3")
	ipAct(tp, formWith("op", "point"), nil, "cmd=show")
	waitText(t, tp, "mapped line from breakpoint list", "Update breakpoint on line 9")
	ipAct(tp, formWith("op", "view"), nil, "view=debug")
	waitText(t, tp, "breakpoint after switching views", "Breakpoint on line 9")
	target.Eval("handleAdd()")
	waitText(t, tp, "authored pause", "press.ts · 9:")
	if !strings.Contains(docText(tp), "const ink: string") || !strings.Contains(docText(tp), "const ink =") {
		t.Fatal("pause did not show both source locations")
	}
	ipAct(tp, formWith("op", "debug"), nil, "cmd=source")
	waitText(t, tp, "selected authored line", "Update breakpoint on line 9")
	if strings.Contains(docText(tp), "Pause only once") || strings.Contains(docText(tp), "Record from line") {
		t.Error("recording controls available during pause")
	}
	if !strings.Contains(docText(tp), "●") {
		t.Error("missing breakpoint indicator in original source")
	}
	ipAct(tp, formWith("op", "srcmap"), nil, "mapCommand=generated")
	waitText(t, tp, "selected generated line", "Update breakpoint on line 3")
	if !strings.Contains(docText(tp), "●") {
		t.Error("missing breakpoint indicator in generated source")
	}
	ipAct(tp, formWith("op", "debugbar"), nil, "cmd=resume")
	wantJS(t, target, "color", `"amber"`)
	if got := server.requests(); !slices.Equal(requests, got) {
		t.Errorf("looking up original source made requests: before %v, after %v", requests, got)
	}
	// A compatible reload should keep the developer's pasted map and
	// breakpoint together, even though neither was sent to the server.
	var before uint64
	tp.do(func(d *Doc) { before = d.ds.ipage.insp.pauseID })
	gen := target.running.Load().gen
	target.Reload()
	target.waitFor("reloaded script", func(d *Doc) bool { return d.ds.gen != gen && d.ds.loadFired })
	target.Eval("handleAdd()")
	inspectWaitForPause(t, tp, before, 3)
	waitText(t, tp, "mapped pause after reload", "press.ts · 9:")
	ipAct(tp, formWith("op", "debugbar"), nil, "cmd=resume")
	wantJS(t, target, "color", `"amber"`)
}

func TestInspectMapInlinePanel(t *testing.T) {
	t.Parallel()
	raw := strings.ReplaceAll(inspectMapSample, "press.ts", "<b>press.ts</b>")
	js := inspectMapSampleJS + "\n//# sourceMappingURL=data:application/json;base64," + base64.StdEncoding.EncodeToString([]byte(raw))
	target := inspectEngineTarget(t, "<script>"+js+"</script>")
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=sources")
	waitText(t, tp, "embedded map", "Original source")
	ipAct(tp, formWith("op", "srcmap"), nil, "mapCommand=original")
	waitText(t, tp, "mapped first line", "Pause on line 7")
	if !strings.Contains(docText(tp), "<b>press.ts</b>") || hasElement(tp, func(n *dom.Node) bool { return n.IsHTMLElement("b") }) {
		t.Fatal("source map filename not shown as plain text")
	}
	ipAct(tp, formWith("op", "srcline"), nil, "line=9")
	ipAct(tp, formWith("op", "srctrace"), nil, "")
	waitText(t, tp, "recording from generated line", "Trace starts when line 3 runs.")
	wantJS(t, target, "(handleAdd(), color)", `"amber"`)
	waitText(t, tp, "trace", "Open in Sources")
	ipAct(tp, formWith("op", "debug"), nil, "cmd=source")
	waitText(t, tp, "trace source", "Pause on line 9")
	ipAct(tp, formWith("op", "engine"), nil, "tool=bytecode")
	waitText(t, tp, "bytecode", "handleAdd")
	tp.do(func(d *Doc) {
		query := d.ds.ipage.insp.engine.inspectCodeQuery
		// The recorded expression starts at palette, after "const ink = ".
		// Keep its exact location when navigating through the original.
		want := inspectCodeLocation(js, 3, 15)
		if query.script != 1 || query.location != want {
			t.Errorf("bytecode did not use the generated position, got %+v, want script 1 offset %d", query, want)
		}
	})
}
