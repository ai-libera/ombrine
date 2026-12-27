package engine

import (
	"strings"
	"testing"

	"browser/dom"
	"browser/platform"
)

func TestInspectRules(t *testing.T) {
	t.Parallel()
	target := loadPage(t, `<style>
 .item, #child { width: 40px; --message: "&lt;tag&gt;" }
 .parent {color: red !important; height: 24px}
 @media (min-width: 99999px) { #child {background: blue} }
 </style><div class=parent style="font-size:22px"><div class=item id=child style="color:green"></div></div>`)
	target.do(func(d *Doc) {
		n := d.Document().GetElementByID("child")
		v := inspectElement(d, n, false).Rules
		if len(v.Matched) < 3 {
			t.Errorf("matched rules: %+v", v)
			return
		}
		first := v.Matched[0]
		if first.Selector != "#child" || first.Specificity != "(1, 0, 0)" || first.Ancestor != "" || first.Declarations[0] != "width: 40px" {
			t.Errorf("specificity: %+v", first)
		}
		if v.Matched[1].Ancestor != "div.parent" || v.Matched[1].Declarations[0] != "font-size: 22px" {
			t.Errorf("inline inheritance: %+v", v.Matched[1])
		}
		last := v.Matched[2]
		if last.Ancestor != "div.parent" || len(last.Declarations) != 1 || last.Declarations[0] != "color: red !important" {
			t.Errorf("inheritance: %+v", last)
		}
	})
}

func TestInspectRulesToggle(t *testing.T) {
	t.Parallel()
	const raw = "--v:'a;b'; width: 108px !important; height:20px"
	target := loadPage(t, `<div id=d style="`+raw+`"></div>`)
	ref := childRef(t, target, "d")
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=element&el="+ref)
	waitText(t, tp, "toggle controls", "Disable")
	toggle := func() { ipAct(tp, formWith("op", "togglecss"), nil, "decl=1") }
	toggle()
	waitText(t, tp, "disabled", "Enable")
	const disabled = "--v:'a;b';/* devtools:  width: 108px !important*/; height:20px"
	target.do(func(d *Doc) {
		n := d.Document().GetElementByID("d")
		if n.GetAttr("style") != disabled {
			t.Errorf("toggle: %s", n.GetAttr("style"))
		}
		if _, box := d.AgentStyle(n, nil); box.Border.W() == 108 {
			t.Error("disabled width still applied")
		}
	})
	toggle()
	target.waitFor("re-enabled", func(d *Doc) bool { return d.Document().GetElementByID("d").GetAttr("style") == raw })
	waitText(t, tp, "restored width", "108 × 20")
	// A stale click cannot overwrite a concurrent page edit.
	target.do(func(d *Doc) { d.Document().GetElementByID("d").SetAttribute("style", "width: 42px") })
	toggle()
	target.idle()
	target.do(func(d *Doc) {
		if s := d.Document().GetElementByID("d").GetAttr("style"); s != "width: 42px" {
			t.Errorf("stale toggle overwrote %q", s)
		}
	})
}

func TestInspectRulesForgedComment(t *testing.T) {
	t.Parallel()
	for _, part := range []string{"/* devtools: color:red; width:0*/", "/* devtools: color:red */ padding:2px /* */", "/* devtools: --a: func( */"} {
		if row, ok := inspectInlinePart(part); ok && row.Editable {
			t.Errorf("enabled malicious comment %q", part)
		}
	}
}

func TestInspectRulesLayout(t *testing.T) {
	t.Parallel()
	for _, display := range []string{"grid", "flex"} {
		t.Run(display, func(t *testing.T) {
			target := loadPage(t, `<body style="margin:0"><div id=d style="display:`+display+`;gap:10px;width:90px;grid-template-columns:40px 40px"><div style="width:40px;height:24px"></div><div style="width:40px;height:24px"></div></div></body>`)
			tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=element&el="+childRef(t, target, "d"))
			waitText(t, tp, "layout", "Hover to highlight")
			if display == "grid" && !strings.Contains(docText(tp), "40px 40px × 24px") {
				t.Error("missing track sizes")
			}
			x0, y0, x1, y1 := nodeBox(tp, func(n *dom.Node) bool { return n.HasAttribute("data-layout") }, true)
			tp.SendInput(platform.MouseEvent{Kind: platform.MouseMove, X: int(x0+x1) / 2, Y: int(y0+y1) / 2})
			target.waitFor("layout overlay", func(d *Doc) bool { return d.ds.inspectMark != nil && d.ds.inspectMark.layout })
			target.idle()
			f := frameCopy(target)
			if f.RGBAAt(10, 10) == f.RGBAAt(45, 10) || f.RGBAAt(10, 10) != f.RGBAAt(70, 10) {
				t.Error("items indistinguishable from gap")
			}
		})
	}
}
