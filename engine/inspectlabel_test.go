package engine

import (
	"net/url"
	"strings"
	"testing"

	"browser/dom"
	"browser/platform"
)

func inspectLabelFixture(t *testing.T) (target, tp *testPage) {
	t.Helper()
	target = inspectEngineTarget(t, `<main><button id="add">Add color</button><button id="other">Other</button></main>`)
	ref := childRef(t, target, "add")
	tp = newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=element&el="+ref)
	waitText(t, tp, "label editor", "Label text")
	return target, tp
}

func TestInspectLabelEditAndUndo(t *testing.T) {
	t.Parallel()
	target, tp := inspectLabelFixture(t)
	const original, edited = "Add color", `Pick <i>ink</i> & "another"`
	var textRef string
	check := func(want string) float64 {
		t.Helper()
		var width float64
		target.do(func(d *Doc) {
			n := d.Document().GetElementByID("add")
			if n.FirstChild == nil || n.FirstChild != n.LastChild || n.FirstChild.Type != dom.TextNode || n.FirstChild.Data != want {
				t.Errorf("expected a single text node %q, got %q", want, n.TextContent())
				return
			}
			if ref := d.AgentRef(n.FirstChild); textRef != "" && textRef != ref {
				t.Error("replaced the text node")
			} else {
				textRef = ref
			}
			_, box := d.AgentStyle(n, nil)
			width = box.Border.W()
		})
		return width
	}
	initial := check(original)
	label := formWith("op", "labeltext")
	tp.do(func(d *Doc) {
		form := findForm(d, label)
		setControls(form, map[string]string{"labelValue": edited})
		d.ds.consumeActivation()
		for _, btn := range form.FormElements() {
			if btn.GetAttr("value") == "apply" {
				d.ds.ipageSubmit(form, btn)
			}
		}
	})
	tp.idle()
	ipAct(tp, label, nil, "") // no explicit command
	check(original)
	ipAct(tp, label, nil, "cmd=apply")
	waitText(t, tp, "label receipt", "Undo label edit")
	if after := check(edited); initial <= 0 || after <= initial {
		t.Errorf("button did not grow: %g → %g", initial, after)
	}
	if u := tp.url(); strings.Contains(u, "labelValue") || strings.Contains(u, "Pick") {
		t.Errorf("label in inspector URL %s", u)
	}

	tp.SendInput(platform.ResizeEvent{W: 360, H: 720})
	tp.idle()
	tp.do(func(d *Doc) {
		for _, ctrl := range findForm(d, label).FormElements() {
			if ctrl.GetAttr("type") == "hidden" {
				continue
			}
			if ctrl.GetAttr("name") == "labelValue" && ctrl.Value() != edited {
				t.Errorf("edited label in field = %q", ctrl.Value())
			}
			rect, ok := d.Layout().BorderBox(ctrl)
			if !ok || rect.W() <= 0 || rect.Min.X < 0 || rect.Max.X > 360 {
				t.Errorf("control %q outside narrow panel: %v", ctrl.GetAttr("name"), rect)
			}
		}
	})

	ax := func(name string) {
		t.Helper()
		ipAct(tp, formWith("op", "view"), nil, "view=accessibility")
		waitText(t, tp, "accessible name", "button · "+name)
		if hasElement(tp, func(n *dom.Node) bool { return n.IsHTMLElement("i") }) {
			t.Error("name was interpreted as markup")
		}
	}
	ax(edited)
	ipAct(tp, formWith("op", "ax"), nil, "cmd=element")
	waitText(t, tp, "Undo on return", "Undo label edit")
	ipAct(tp, label, map[string]string{"labelValue": "unused draft"}, "cmd=undo")
	tp.waitFor("undo completed", func(d *Doc) bool {
		e := d.ds.ipage.insp.snap.El
		return e != nil && e.LabelText.text == original && !strings.Contains(d.Document().Body().TextContent(), "Undo label edit")
	})
	if restored := check(original); restored != initial {
		t.Errorf("button width after Undo = %g, want %g", restored, initial)
	}
	ax(original)
}

func TestInspectLabelStale(t *testing.T) {
	t.Parallel()
	for _, cmd := range []string{"apply", "undo"} {
		t.Run(cmd, func(t *testing.T) {
			target, tp := inspectLabelFixture(t)
			label := formWith("op", "labeltext")
			want := "Add color"
			if cmd == "undo" {
				ipAct(tp, label, map[string]string{"labelValue": "Developer edit"}, "cmd=apply")
				waitText(t, tp, "undo available", "Undo label edit")
				want = "Page edit"
			}
			// The target handles the page's change before the inspector
			// task, but the submitted form is still the earlier snapshot.
			resume := holdInspectTarget(t, target)
			target.post("internal-page", func() {
				n := target.cur.doc.GetElementByID("add")
				if cmd == "undo" {
					n.FirstChild.SetData(want)
				} else {
					n.SetTextContent(want) // new text node, same literal
				}
			})
			ipAct(tp, label, map[string]string{"labelValue": "Unused"}, "cmd="+cmd)
			resume()
			waitText(t, tp, "stale edit refused", "The label changed")
			target.do(func(d *Doc) {
				if got := d.Document().GetElementByID("add").TextContent(); got != want {
					t.Errorf("stale %s wrote %q, want %q", cmd, got, want)
				}
			})
		})
	}
}

func TestInspectLabelSelection(t *testing.T) {
	t.Parallel()
	target, tp := inspectLabelFixture(t)
	a, b := childRef(t, target, "add"), childRef(t, target, "other")
	selectRef := func(ref string) {
		t.Helper()
		tp.do(func(d *Doc) {
			d.ds.ipageRun(url.Values{"op": {"sel"}, "el": {ref}}, false, nil)
		})
	}
	wait := func(ref string) {
		t.Helper()
		tp.waitFor("label of "+ref, func(d *Doc) bool {
			s := &d.ds.ipage.insp.labelEdit
			return s.bound.ref == ref && s.pending == nil
		})
	}
	var old url.Values
	resume := holdInspectTarget(t, target)
	tp.do(func(d *Doc) {
		form := findForm(d, formWith("op", "labeltext"))
		old, _ = channelValues(formData(form, nil))
		old.Set("cmd", "apply")
		old.Set("labelValue", "Queued edit")
		d.ds.ipageRun(old, false, nil)
		if d.ds.ipage.insp.labelEdit.pending == nil {
			t.Error("expected a pending edit")
		}
	})
	selectRef(b)
	resume()
	wait(b)
	selectRef(a)
	wait(a)
	tp.do(func(d *Doc) {
		d.ds.ipageRun(old, false, nil) // old selection, same element
		form := findForm(d, formWith("op", "labeltext"))
		q, _ := channelValues(formData(form, nil))
		q.Set("cmd", "apply")
		q.Set("labelValue", "Previous document")
		q.Set("document", "0")
		d.ds.ipageRun(q, false, nil)
		if d.ds.ipage.insp.labelEdit.pending != nil {
			t.Error("accepted a retired form")
		}
	})
	target.idle()
	target.do(func(d *Doc) {
		if d.Document().GetElementByID("add").TextContent() != "Add color" || d.Document().GetElementByID("other").TextContent() != "Other" {
			t.Error("a retired edit changed a label")
		}
	})
}

func TestInspectLabelBoundaries(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<main>
<h1 id=h>Title</h1><p id=p>Words</p><a id=a href="/">Link</a><label id=l for=i>Name</label>
<input id=i value="Name"><textarea id=field>Text</textarea><select><option id=option>Option</option></select>
<p id=mixed>Text <b>here</b></p><span id=separate>A<!--comment-->B</span><p id=empty></p>
<div id=edit contenteditable><span id=child>Text</span></div><div id=host><span id=slot>Text</span></div>
<style id=css>body {color:red}</style><script type="text/plain" id=js>Literal</script>
<svg><foreignObject><p id=foreign>Title</p></foreignObject></svg><x-widget><p id=custom>Title</p></x-widget>
<iframe srcdoc="<button id='inside'>Child</button>"></iframe>
</main>`)
	target.do(func(d *Doc) {
		doc := d.Document()
		root, err := doc.GetElementByID("host").AttachShadow(dom.ShadowRootInit{Mode: dom.ShadowOpen})
		if err != nil {
			t.Error(err)
			return
		}
		shadow := doc.CreateElement("p")
		shadow.SetTextContent("Title")
		root.AppendChild(shadow)
		if inspectLabelText(d, shadow).ref != "" {
			t.Error("offered shadow label")
		}
		for _, id := range []string{"h", "p", "a", "l"} {
			n := doc.GetElementByID(id)
			if v := inspectLabelText(d, n); v.ref == "" || v.node == "" || v.text != n.TextContent() {
				t.Errorf("missing label for %q", id)
			}
		}
		for _, id := range []string{"i", "field", "option", "mixed", "separate", "empty", "child", "slot", "css", "js", "foreign", "custom"} {
			if n := doc.GetElementByID(id); n == nil || inspectLabelText(d, n).ref != "" {
				t.Errorf("expected read-only element %q", id)
			}
		}
		frames := d.ds.childFrames()
		if len(frames) != 1 {
			t.Error("missing frame")
			return
		}
		child := frames[0]
		n := child.doc.GetElementByID("inside")
		if n == nil || inspectLabelText(d, n).ref != "" || inspectLabelText(&Doc{ds: child}, n).ref != "" {
			t.Error("expected read-only frame label")
		}
	})
	if !inspectLabelValid(strings.Repeat("x", inspectLabelBytes)) {
		t.Error("rejected label at limit")
	}
	for _, s := range []string{"one\ntwo", "one\ttwo", "\u202e", "\u2028", "\xff", strings.Repeat("é", 1+inspectLabelBytes/2)} {
		if inspectLabelValid(s) {
			t.Errorf("accepted %.22q", s)
		}
	}
}
