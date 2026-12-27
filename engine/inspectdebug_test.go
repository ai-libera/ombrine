package engine

import (
	"strings"
	"testing"

	"browser/dom"
)

func TestInspectDebug(t *testing.T) {
	t.Parallel()
	target := loadPage(t, "<title>Debug target</title>")
	tp := newInspectPage(t, fakeInspectHost{"t1": {page: target.Page}}, "tab=t1&view=debug")
	waitText(t, tp, "debug controls", "Capture up to")
	action := func(cmd string) { ipAct(tp, formWith("op", "debug"), nil, "cmd="+cmd) }
	action("wait")
	waitText(t, tp, "trace enabled", "Recording enabled")
	evalJS(target, `(function hit(x){
 debugger;
 return x+1;
 })("<b>test</b>")`)
	waitText(t, tp, "trace", "hit")
	if hasElement(tp, func(n *dom.Node) bool { return n.IsHTMLElement("b") }) || !strings.Contains(docText(tp), "<b>test</b>") {
		t.Fatalf("argument preview: %s", docText(tp))
	}
	action("stop")
	if strings.Contains(docText(tp), "Recording enabled") {
		t.Fatal("trace still active")
	}
	action("next")
	waitText(t, tp, "step forward", "return x+1")
	action("prev")
	waitText(t, tp, "step back", "1 /")
	action("clear")
	if strings.Contains(docText(tp), "hit") {
		t.Fatal("trace still displayed")
	}
}

func TestInspectDebugNavigation(t *testing.T) {
	t.Parallel()
	target := loadPage(t, "<title>First</title>")
	tp := newInspectPage(t, fakeInspectHost{"t1": {page: target.Page}}, "tab=t1")
	waitText(t, tp, "snapshot", "First")
	ipAct(tp, formWith("op", "view"), nil, "view=debug")
	ipAct(tp, formWith("op", "debug"), nil, "cmd=record")
	waitText(t, tp, "recording", "Recording enabled")
	target.Eval("var firstDocument = 42;")
	waitText(t, tp, "first source", "firstDocument")
	second := newServer(t, map[string]string{"/next": "<title>Second</title><script>debugger;var secondDocument=1</script>"})
	target.load(second.URL + "/next")
	waitText(t, tp, "second page", "Second")
	text := docText(tp)
	if strings.Contains(text, "firstDocument") || strings.Contains(text, "secondDocument") || strings.Contains(text, "Recording enabled") {
		t.Fatalf("trace crossed navigation: %s", text)
	}
}
