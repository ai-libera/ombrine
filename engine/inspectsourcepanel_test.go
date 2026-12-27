package engine

import (
	"strings"
	"testing"

	"browser/dom"
)

func TestInspectSourcePanel(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<script>window.price=12</script><script>function addFee(n){
 const total = n + 3;
 return total;
}
// <b>private example</b></script>`)
	tp := newInspectPage(t, fakeInspectHost{"t1": {page: target.Page}}, "tab=t1")
	waitText(t, tp, "snapshot", "Code typed here runs in")
	act := func(op, button string) { ipAct(tp, formWith("op", op), nil, button) }
	act("view", "view=sources")
	waitText(t, tp, "first script", "window.price=12")
	ipAct(tp, formWith("op", "srcsearch"), map[string]string{"term": "CONST TOTAL"}, "")
	waitText(t, tp, "matched source", "const total")
	act("srcmatch", "match=0")
	waitText(t, tp, "selected line", "Record from line 2")
	if !strings.Contains(docText(tp), "<b>private example</b>") || hasElement(tp, func(n *dom.Node) bool { return n.IsHTMLElement("b") }) {
		t.Fatal("source not shown as plain text")
	}
	tp.do(func(d *Doc) {
		if strings.Contains(d.ds.url.String(), "TOTAL") {
			t.Error("search term leaked to URL")
		}
	})
	act("srctrace", "")
	waitText(t, tp, "line armed", "Trace starts when line 2 runs.")
	if got := evalJS(target, "addFee(12)"); got != "15" {
		t.Fatal(got)
	}
	waitText(t, tp, "line reached", "Open in Sources")
	if !strings.Contains(docText(tp), "(12)") {
		t.Fatal(docText(tp))
	}
	act("debug", "cmd=source")
	waitText(t, tp, "linked source", "Record from line 2")
	act("srcline", "line=3")
	waitText(t, tp, "new selection", "Record from line 3")
	ipAct(tp, formWith("op", "srcgoto"), map[string]string{"line": "1"}, "")
	waitText(t, tp, "go to line", "Record from line 1")
	ipChange(tp, formWith("op", "srcfile"), "script", "1")
	waitText(t, tp, "switch file", "window.price=12")
}
