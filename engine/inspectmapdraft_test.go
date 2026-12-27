package engine

import (
	"net/url"
	"strings"
	"testing"

	"browser/dom"
)

func inspectMapDraftField(d *Doc) *dom.Node {
	f := findForm(d, formWith("op", "srcmap"))
	if f != nil {
		for _, n := range f.FormElements() {
			if n.GetAttr("name") == "mapJSON" {
				return n
			}
		}
	}
	return nil
}

func TestInspectMapDraftByteLimit(t *testing.T) {
	t.Parallel()
	var s inspectSourceState
	text := strings.Repeat("é", inspectMapBytes/2)
	s.saveMapDraft(text)
	if s.mapDraft != text {
		t.Fatal("draft at limit was not retained")
	}
	s.saveMapDraft(text + "x")
	if s.mapDraft != "" || s.mapIssue != inspectMapFull {
		t.Error("over-limit draft was retained or clipped")
	}
	// A draft at the byte limit must also fit after the textarea is
	// submitted with CRLF newlines by the internal form channel.
	src := inspectMapTestSource(inspectMapSampleJS)
	st := inspectDoc{document: 1, snap: inspectSnap{Sources: []inspectSource{src}, Scripting: true}}
	st.sourcePanel()
	st.source.mapEditing = true
	input := inspectMapSample + strings.Repeat(" ", inspectMapBytes-len(inspectMapSample))
	st.sourceMapAction(url.Values{"document": {"1"}, "script": {"1"}, "mapCommand": {"apply"},
		"mapJSON": {strings.ReplaceAll(input, "\n", "\r\n")}})
	if !st.sourcePanel().Manual {
		t.Error("form submission expanded a valid draft past the byte limit")
	}
}

func TestInspectMapDraftAcrossPanels(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, "<script>"+inspectMapSampleJS+"</script><script>window.second=1</script>")
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=sources")
	waitText(t, tp, "captured script", "Add source map")
	act := func(op, cmd string) { ipAct(tp, formWith("op", op), nil, cmd) }
	act("srcmap", "mapCommand=edit")
	waitText(t, tp, "input", "Paste a version 3")
	draft := "\n" + strings.ReplaceAll(inspectMapSample, "press.ts", "</textarea><i>draft & é.ts</i>") + "\n"
	tp.do(func(d *Doc) { inspectMapDraftField(d).SetValue(draft) })
	act("view", "view=console")
	waitText(t, tp, "Console", "Code typed here runs in")
	tp.do(func(d *Doc) {
		if d.ds.ipage.insp.source.mapDraft != draft || strings.Contains(d.URL(), "draft") || strings.Contains(d.URL(), "mapJSON") {
			t.Error("map input was lost or entered the URL")
		}
	})
	act("view", "view=sources")
	waitText(t, tp, "editor restored", "Paste a version 3")
	tp.do(func(d *Doc) {
		if field := inspectMapDraftField(d); field == nil || field.Value() != draft {
			t.Error("restored draft differs from original input")
		}
	})
	if hasElement(tp, func(n *dom.Node) bool { return n.IsHTMLElement("i") }) {
		t.Error("draft became markup")
	}
	act("srcmap", "mapCommand=apply")
	waitText(t, tp, "applied draft", "Pause on line 7")
	tp.do(func(d *Doc) {
		if s := d.ds.ipage.insp.source; s.mapEditing || s.mapDraft != "" {
			t.Error("applying a map kept the draft")
		}
	})
	act("srcmap", "mapCommand=generated")
	act("srcmap", "mapCommand=edit")
	tp.do(func(d *Doc) { inspectMapDraftField(d).SetValue("temporary") })
	act("view", "view=console")
	act("view", "view=sources")
	waitText(t, tp, "temporary draft", "Paste a version 3")
	act("srcmap", "mapCommand=cancel")
	act("srcmap", "mapCommand=edit")
	tp.do(func(d *Doc) {
		field := inspectMapDraftField(d)
		if field == nil || field.Value() != "" {
			t.Error("cancel retained a draft")
			return
		}
		field.SetValue("first script only")
	})
	act("view", "view=console")
	act("view", "view=sources")
	waitText(t, tp, "first script editor", "Paste a version 3")
	ipChange(tp, formWith("op", "srcfile"), "script", "2")
	waitText(t, tp, "other script", "window.second=1")
	tp.do(func(d *Doc) {
		if s := d.ds.ipage.insp.source; s.mapEditing || s.mapDraft != "" {
			t.Error("a script change carried the draft to another source")
		}
	})
}

func TestInspectMapDraftClearedOnBrowserReload(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, "<script>"+inspectMapSampleJS+"</script>")
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=sources")
	defer target.releaseDebugger()
	waitText(t, tp, "script", "Add source map")
	inspectArmLine(t, tp, 3, "")
	waitText(t, tp, "armed", "Breakpoint on line 3")
	act := func(op, cmd string) { ipAct(tp, formWith("op", op), nil, cmd) }
	act("view", "view=sources")
	waitText(t, tp, "script", "Add source map")
	act("srcmap", "mapCommand=edit")
	tp.do(func(d *Doc) { inspectMapDraftField(d).SetValue(inspectMapSample) })
	act("view", "view=debug")
	act("point", "cmd=show")
	waitText(t, tp, "editor after following breakpoint", "Paste a version 3")
	tp.do(func(d *Doc) {
		if field := inspectMapDraftField(d); field == nil || field.Value() != inspectMapSample {
			t.Error("following this script’s breakpoint dropped its draft")
		}
	})
	act("view", "view=console")
	var doc uint64
	tp.do(func(d *Doc) {
		st := d.ds.ipage.insp
		doc = st.document
		if st.source.mapDraft != inspectMapSample {
			t.Error("draft missing before reload")
		}
	})
	target.Reload()
	target.idle()
	tp.do(func(d *Doc) { d.ds.inspectSnapshot(true) })
	tp.waitFor("reloaded target", func(d *Doc) bool {
		st := d.ds.ipage.insp
		return st.document != doc && st.snap.Answered && st.activePoints()
	})
	act("view", "view=sources")
	waitText(t, tp, "generated source after reload", "Add source map")
	tp.do(func(d *Doc) {
		if s := d.ds.ipage.insp.source; s.mapEditing || s.mapDraft != "" || inspectMapDraftField(d) != nil {
			t.Error("browser reload retained an unapplied draft")
		}
	})
}
