package engine

import (
	"fmt"
	"strings"
	"testing"

	"browser/dom"
	"browser/platform"
)

func TestInspectAccessibility(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<main><button id="add">Add color</button>
	<button id="third" tabindex="2" aria-label="Next ink"></button>
	<label for="pw">Account</label><input id="pw" type="password">
	<button id="first" tabindex="1" aria-labelledby="sw"></button><span id="sw">Pick &lt;i&gt;ink&lt;/i&gt;</span>
	<button id="omit" hidden>Invisible</button><button disabled>Disabled</button></main>
	<script>document.getElementById("pw").value="sample-field-value"</script>`)
	ref := childRef(t, target, "add")
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=element&el="+ref)
	waitText(t, tp, "selected element", "button#add")
	ipAct(tp, formWith("op", "view"), nil, "view=accessibility")
	waitText(t, tp, "accessible name", "button · Add color")
	waitText(t, tp, "name source", "Contents")
	if text := docText(tp); strings.Contains(text, "sample-field-value") || strings.Contains(text, "Invisible") {
		t.Errorf("unexpected form value or hidden descendant in %q", text)
	}
	if hasElement(tp, func(n *dom.Node) bool { return n.IsHTMLElement("i") }) {
		t.Error("accessible name interpreted as markup")
	}
	ipAct(tp, formWith("op", "ax"), nil, "cmd=order")
	tp.waitFor("keyboard order", func(d *Doc) bool { v := d.ds.ipage.insp.snap.Access; return v != nil && v.Order })
	var first string
	tp.do(func(d *Doc) {
		v := d.ds.ipage.insp.snap.Access
		if len(v.Rows) != 4 || v.Selected == nil || v.Selected.Position != 3 {
			t.Errorf("wrong traversal %+v", v)
			return
		}
		for i, label := range []string{"button#first", "button#third", "button#add", "input#pw"} {
			if v.Rows[i].Label != label || v.Rows[i].Position != i+1 {
				t.Errorf("position %d = %+v", i, v.Rows[i])
			}
		}
		first = v.Rows[0].Ref
	})
	ipAct(tp, formWith("pick", first), nil, "pick="+first)
	waitText(t, tp, "related element name", "Related element")
	waitText(t, tp, "selected accessible name", "button · Pick <i>ink</i>")
	if got := evalJS(target, "document.activeElement.id"); got != `""` {
		t.Errorf("selection focused target %q", got)
	}
	target.Eval(`document.getElementById('sw').textContent="Choose ink"`)
	waitText(t, tp, "updated accessible name", "button · Choose ink")
	ipAct(tp, formWith("op", "ax"), nil, "cmd=element")
	waitText(t, tp, "back to selected DOM element", "button#first")
	waitText(t, tp, "element panel", "Box model")
}

// Name source and state labels must stay legible even with the long
// accessible names and unbroken element IDs often found on real pages.
func TestInspectAccessibilityLayout(t *testing.T) {
	t.Parallel()
	id := "add-" + strings.Repeat("x", 96)
	target := inspectEngineTarget(t, `<main><button id="`+id+`">`+strings.Repeat("y", 160)+`</button></main>`)
	ref := childRef(t, target, id)
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=accessibility&el="+ref)
	waitText(t, tp, "name from contents", "Contents")
	for _, w := range []int{1200, 360} {
		tp.SendInput(platform.ResizeEvent{W: w, H: 720})
		tp.idle()
		tp.do(func(d *Doc) {
			for _, sel := range []string{"#accessibility .detail td.k", "#accessibility .ax", "#accessibility .axorder", "#accessibility .ax button"} {
				n, _ := d.Document().QuerySelector(sel)
				if n == nil {
					t.Errorf("missing %s", sel)
					continue
				}
				box, ok := d.Layout().BorderBox(n)
				if !ok || box.W() < 24 || box.Min.X < 0 || box.Max.X > float64(w) {
					t.Errorf("at %d px %s outside panel or squeezed: %v", w, sel, box)
				}
				if sel == "#accessibility .detail td.k" && box.H() > 48 {
					t.Errorf("at %d px name source label wraps vertically: %v", w, box)
				}
			}
		})
	}
}

func TestInspectAccessibilityBounds(t *testing.T) {
	t.Parallel()
	var html strings.Builder
	html.WriteString(`<button id="hidden" style="display:none">Missing</button><iframe srcdoc="<button>Child button</button>"></iframe>`)
	for i := range inspectAXRows + 30 {
		fmt.Fprintf(&html, `<button id="b%d" tabindex="%d">Test %d</button>`, i, 1+i%3, i)
	}
	target := inspectEngineTarget(t, html.String())
	hidden := childRef(t, target, "hidden")
	target.do(func(d *Doc) {
		if _, limited := d.ds.tabOrderWithin(5); !limited {
			t.Error("unbounded traversal")
		}
		for _, order := range []bool{false, true} {
			v := inspectAccess(d, hidden, order)
			if v == nil || v.Selected == nil || v.Selected.Exposed || !v.Limited || len(v.Rows) != inspectAXRows {
				t.Errorf("bounds or visibility, order=%t", order)
				continue
			}
			for _, row := range v.Rows {
				if row.Name == "Child button" || row.Name == "Missing" {
					t.Errorf("unexpected row %+v", row)
				}
			}
			if order && (v.Rows[0].Label != "button#b0" || v.Rows[1].Label != "button#b3") {
				t.Errorf("positive tabindex was not stable")
			}
		}
	})
}
