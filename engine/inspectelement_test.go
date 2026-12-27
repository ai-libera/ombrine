package engine

import (
	"strings"
	"testing"

	"browser/dom"
	"browser/platform"
)

func TestInspectInline(t *testing.T) {
	t.Parallel()
	target := loadPage(t, `<div id=d style="width:60px;height:20px">text</div>`)
	ref := childRef(t, target, "d")
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=element&el="+ref)
	waitText(t, tp, "editor", "Inline CSS")
	clickWhere(tp, named("textarea", "css", ""))
	tp.key("a", primaryMod())
	tp.typeText("width:89px;height:24px")
	waitText(t, tp, "updated box model", "89 × 24")
	if strings.Contains(tp.url(), "css=") {
		t.Errorf("stylesheet leaked into inspector URL %s", tp.url())
	}
	// A subsequent script update must reach the editor as well as the
	// computed-style view, even when the editor still has focus.
	target.do(func(d *Doc) { d.Document().GetElementByID("d").SetAttribute("style", "width:123px") })
	tp.waitFor("editor reflects page update", func(d *Doc) bool {
		n := d.Document().GetElementByID("inline-" + ref)
		return n != nil && n.Value() == "width:123px"
	})
	tp.do(pastInputDelay)
	tp.typeText(";height:35px")
	waitText(t, tp, "new width preserved", "123 × 35")
	tp.key("a", primaryMod())
	tp.key("Backspace", 0)
	target.waitFor("cleared inline style", func(d *Doc) bool {
		return !d.Document().GetElementByID("d").HasAttribute("style")
	})
}

func TestInspectInlineUntrusted(t *testing.T) {
	t.Parallel()
	target := loadPage(t, `<div id=d style="--label:'&lt;/textarea&gt;&lt;img&gt;'"></div><div id=b style="color:red&#x202e;"></div>`)
	ref := childRef(t, target, "d")
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=element&el="+ref)
	waitText(t, tp, "editor", "Inline CSS")
	if hasElement(tp, func(n *dom.Node) bool { return n.IsHTMLElement("img") }) {
		t.Fatal("inline style escaped textarea")
	}
	target.do(func(d *Doc) {
		if !inspectElement(d, d.Document().GetElementByID("b"), false).ReadOnly {
			t.Error("sanitized style can be written back")
		}
	})
}

func TestInspectHover(t *testing.T) {
	t.Parallel()
	target := loadPage(t, `<body style="margin:0"><div id=d><div id=c style="width:80px;height:20px"></div></div></body>`)
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=element&el="+childRef(t, target, "d"))
	waitText(t, tp, "child link", "div#c")
	x0, y0, x1, y1 := nodeBox(tp, named("button", "el", childRef(t, target, "c")), true)
	before := frameCopy(target)
	tp.SendInput(platform.MouseEvent{Kind: platform.MouseMove, X: int((x0 + x1) / 2), Y: int((y0 + y1) / 2)})
	target.waitFor("highlighted child", func(d *Doc) bool {
		return d.ds.inspectMarkRect().W() == 80
	})
	target.idle()
	after := frameCopy(target)
	if before.RGBAAt(10, 10) == after.RGBAAt(10, 10) || before.RGBAAt(100, 10) != after.RGBAAt(100, 10) {
		t.Fatal("expected overlay within the child border box")
	}
	tp.SendInput(platform.MouseEvent{Kind: platform.MouseLeave})
	target.waitFor("highlight cleared", func(d *Doc) bool { return d.ds.inspectMark == nil })
	target.idle()
	if before.RGBAAt(10, 10) != frameCopy(target).RGBAAt(10, 10) {
		t.Fatal("overlay retained after mouse leave")
	}
}
