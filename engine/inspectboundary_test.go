package engine

import (
	"context"
	"net/url"
	"strconv"
	"testing"
	"time"

	"browser/dom"
)

type inspectSpellChecker struct {
	*fakeSpell
	focused bool // inspector loop only
}

func (s *inspectSpellChecker) SpellFieldFocused() { s.focused = true }

// A standalone inspector uses the window's normal engine configuration.
// Focusing a line number must not enable dictionary downloads.
func TestInspectNoSpellCheck(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, "<script>window.count = 1;</script>")
	checker := &inspectSpellChecker{fakeSpell: newFakeSpell()}
	tp := newTestPage(t, false, func(c *Config) {
		c.Inspect = fakeInspectHost{"t": {page: target.Page}}
		c.Spell = checker
	})
	tp.load("about:inspect?tab=t&view=sources")
	waitText(t, tp, "source selection", "Go to line")
	tp.do(func(d *Doc) {
		var line *dom.Node
		d.Document().Walk(func(n *dom.Node) bool {
			if isTextControl(n) {
				if spellTextControl(n) {
					t.Errorf("inspector field %q opted into spell checking", n.GetAttr("name"))
				}
				if n.GetAttr("name") == "line" {
					line = n
				}
			}
			return true
		})
		if line == nil {
			t.Error("missing line control")
			return
		}
		d.ds.focus(line, false)
		d.ds.syncEdit(line)
		d.ds.spellTick()
		if d.Document().Focused() != line || checker.focused {
			t.Errorf("line field focused=%v, requested a dictionary=%v", d.Document().Focused() == line, checker.focused)
		}
	})
}

// Inspector commands only come from the trusted internal page channel.
// Restoring a view or receiving an unactivated form must stay read-only.
func TestInspectSourceActionBoundary(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, "<script>window.count=1</script>")
	f := &fakeInspect{page: target.Page}
	tp := newInspectPage(t, fakeInspectHost{"t1": f}, "tab=t1&view=sources&op=srctrace&mode=pause")
	waitText(t, tp, "source shown", "Record from line 1")
	tp.do(func(d *Doc) {
		if d.ds.scripting || d.ds.ipage.insp.debug != nil {
			t.Error("inspector load ran script or activated tracing")
		}
		form := findForm(d, formWith("op", "srctrace"))
		if form == nil {
			t.Error("no record form")
			return
		}
		pastInputDelay(d)
		d.ds.lastActivation = time.Time{}
		d.ds.submitForm(form, nil, false)
		for _, el := range form.FormElements() {
			if el.GetAttr("name") == "mode" && el.GetAttr("value") == "pause" {
				d.ds.submitForm(form, el, false)
				return
			}
		}
		t.Error("no breakpoint button")
	})
	tp.idle()
	tp.do(func(d *Doc) {
		if d.ds.ipage.insp.debug != nil || target.debugPause.Load() != nil {
			t.Error("tracing or breakpoint enabled without activation")
		}
	})
}

func TestInspectDocumentBindingAfterTabRestore(t *testing.T) {
	t.Parallel()
	// Discard and restore keep the tab recorder. A replacement page can
	// have the same URL, title and document counters as its predecessor.
	s := newServer(t, map[string]string{"/p": "<title>Same</title>"})
	first, next := newWebPage(t), newWebPage(t)
	first.load(s.URL + "/p")
	next.load(s.URL + "/p")
	if first.running.Load().gen != next.running.Load().gen || first.AgentGeneration() != next.AgentGeneration() {
		t.Fatal("test needs matching page-local counters")
	}
	tab := &fakeInspect{page: first.Page}
	tp := newInspectPage(t, fakeInspectHost{"t": tab}, "tab=t")
	waitText(t, tp, "first console", "Code typed here runs in")
	var prior uint64
	tp.waitFor("first console ready", func(d *Doc) bool {
		st := d.ds.ipage.insp
		if st.snapBusy || !st.snap.Answered {
			return false
		}
		prior = st.document
		d.Document().GetElementByID("src").SetValue("previous draft")
		tab.mu.Lock()
		tab.page = next.Page
		tab.mu.Unlock()
		d.ds.inspectSnapshot(false)
		return true
	})
	tp.waitFor("new controls after restore", func(d *Doc) bool {
		st := d.ds.ipage.insp
		n := d.Document().GetElementByID("src")
		return st.document > prior && st.snap.page == next.Page && n != nil &&
			n.GetAttr("data-document") == strconv.FormatUint(st.document, 10)
	})
	tp.do(func(d *Doc) {
		if v := d.Document().GetElementByID("src").Value(); v != "" {
			t.Errorf("replacement page retained Console draft %q", v)
		}
	})
}

func TestInspectDocumentBinding(t *testing.T) {
	t.Parallel()
	target := loadPage(t, "<title>Original</title>")
	other := loadPage(t, "<title>Other</title>")
	tp := newInspectPage(t, fakeInspectHost{"t1": {page: target.Page}, "t2": {page: other.Page}}, "tab=t1")
	waitText(t, tp, "snapshot", "Code typed here runs in")
	var originalGen uint64
	tp.do(func(d *Doc) {
		st := d.ds.ipage.insp
		originalGen = st.snap.gen
		doc := strconv.FormatUint(st.document, 10)
		visits := strconv.FormatUint(st.snap.inspectEpoch, 10)
		for _, extra := range []url.Values{
			{"tab": {"t2"}, "document": {doc}, "visits": {visits}},
			{"document": {strconv.FormatUint(st.document+1, 10)}, "visits": {visits}},
			{"document": {doc}, "visits": {strconv.FormatUint(st.snap.inspectEpoch+1, 10)}},
			{"visits": {visits}},
			{"document": {doc}},
		} {
			extra.Set("op", "eval")
			extra.Set("src", "1+1")
			d.ds.ipageRun(extra, false, nil)
			if st.evalSeq != 0 || d.ds.inspectView().Get("tab") != "t1" {
				t.Error("accepted a different target or stale revision")
			}
		}
		d.Document().GetElementByID("src").SetValue("unsent")
	})
	next := newServer(t, map[string]string{"/next": "<title>New document</title>"})
	target.load(next.URL + "/next")
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	if _, err := target.agentEvalForDocument(ctx, "document.title='changed'", nil, 1024, originalGen); err == nil {
		t.Fatal("evaluation accepted after navigation")
	}
	waitText(t, tp, "navigation", "New document")
	tp.do(func(d *Doc) {
		if d.Document().GetElementByID("src").Value() != "" {
			t.Error("unsent command kept across documents")
		}
	})
}
