package engine

import (
	"fmt"
	"image"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"browser/css"
	"browser/dom"
	"browser/js"
	"browser/platform"
)

func inspectEngineTarget(t *testing.T, body string, mod ...func(*Config)) *testPage {
	t.Helper()
	server := newServer(t, map[string]string{"/p": "<!doctype html><meta charset=utf-8>" + body})
	tp := newWebPage(t, append([]func(*Config){func(c *Config) { c.Inspect = fakeInspectHost{} }}, mod...)...)
	tp.load(server.URL + "/p")
	return tp
}

func inspectOpenTool(t *testing.T, target *testPage, tool string) *testPage {
	t.Helper()
	return newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=engine&tool="+tool)
}

func TestInspectEngineTree(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<style>#a::before{content:'Before'}</style>
<div id=a>hello<div id=clip style="overflow:hidden;width:150px;height:60px;border-radius:4px">
<div id=box style="opacity:.5;width:80px;height:73px;background:orange">contents</div>
</div>world</div>`)
	ref := childRef(t, target, "box")
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=element&el="+ref)
	waitText(t, tp, "element", "Box model")
	act := func(op, button string) { ipAct(tp, formWith("op", op), nil, button) }
	act("engine", "tool=layout")
	waitText(t, tp, "layout", "Layout boxes")
	for _, s := range []string{"80 × 73", "anonymous", "::before", "div#box"} {
		if !strings.Contains(docText(tp), s) {
			t.Errorf("missing %q in layout: %s", s, docText(tp))
		}
	}
	var row, cmd int
	tp.do(func(d *Doc) {
		v := d.ds.ipage.insp.snap.Engine.Tree
		if v.Selected == nil || v.Selected.Ref != ref || v.Selected.Other == 0 || v.Selected.Parent == 0 {
			t.Errorf("selected box: %+v", v.Selected)
			return
		}
		row, cmd = v.Selected.ID, v.Selected.Other
		if m := v.Selected.BoxModel(); m == nil || m.W != "80" || m.H != "73" {
			t.Errorf("missing content dimensions: %+v", m)
		}
	})
	if !hasElement(tp, func(n *dom.Node) bool { return n.GetAttr("aria-label") == "Box model in CSS pixels" }) {
		t.Error("selected box has no model")
	}
	act("enginerow", fmt.Sprintf("other=%d", row))
	waitText(t, tp, "paint", "Paint commands")
	tp.do(func(d *Doc) {
		v := d.ds.ipage.insp.snap.Engine.Tree
		s := v.Selected
		if !v.Paint || s == nil || s.ID != cmd || s.Other != row || !strings.Contains(s.Detail, "opacity=0.5") || len(s.Clips) == 0 ||
			!strings.Contains(s.Clips[0], "overflow rounded") || v.Damage.Seq == 0 {
			t.Errorf("selected command %+v, damage %+v", s, v.Damage)
		}
	})
	act("enginerow", fmt.Sprintf("other=%d", cmd))
	waitText(t, tp, "box jump", "Layout boxes")
	act("enginerow", "pick="+ref)
	waitText(t, tp, "element again", "Box model")
	act("engine", "tool=paint")
	waitText(t, tp, "paint from element", "Paint commands")
	tp.do(func(d *Doc) {
		v := d.ds.ipage.insp.snap.Engine.Tree
		if v.Selected == nil || v.Selected.Ref != ref {
			t.Errorf("paint selection: %+v", v.Selected)
		}
	})
}

func TestInspectEnginePaging(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<main>`+strings.Repeat(`<div style="width:80px;height:5px"></div>`, 120)+`<div id=end>more</div></main>`)
	tp := inspectOpenTool(t, target, "layout")
	waitText(t, tp, "boxes", "Layout boxes")
	check := func(want int) {
		tp.waitFor("row selection", func(d *Doc) bool {
			v := d.ds.ipage.insp.snap.Engine.Tree
			return len(v.Rows) <= inspectTreeRows && v.Selected != nil && v.Selected.ID == want
		})
	}
	ipAct(tp, formWith("op", "enginerow"), nil, "row=49")
	check(49)
	// Enter in the row field must not activate a pager, pause or frame button.
	enter := func(row string) {
		tp.do(func(d *Doc) {
			f := findForm(d, formWith("op", "enginerow"))
			if f != nil {
				for _, el := range f.FormElements() {
					if el.GetAttr("name") == "jump" {
						el.SetValue(row)
						pastInputDelay(d)
						d.ds.notifyActivation()
						d.ds.implicitSubmit(el)
						return
					}
				}
			}
			t.Error("missing jump field")
		})
		tp.idle()
	}
	enter("104")
	check(104)
	ipAct(tp, formWith("op", "enginerow"), map[string]string{"jump": "-42"}, "")
	check(104)
	ipAct(tp, formWith("op", "enginerow"), map[string]string{"jump": "2"}, "")
	check(2)
	ipAct(tp, formWith("op", "engine"), nil, "tool=paint")
	waitText(t, tp, "paint pager", "Recent repaints")
	enter("57")
	check(57)
	if strings.Contains(tp.url(), "jump") || strings.Contains(tp.url(), "row=") {
		t.Fatal(tp.url())
	}
}

func TestInspectPaintDamage(t *testing.T) {
	t.Parallel()
	l := &inspectPaintLog{}
	l.present(800, 600)
	old := l.damage(0)
	if !old.Full || old.Count != 1 || old.Text != "(0, 0) 800 × 600" {
		t.Fatal(old)
	}
	d := []image.Rectangle{image.Rect(7, 12, 16, 30), image.Rect(0, 28, 21, 34)}
	l.next.fallback = "disabled"
	l.regions(d, 12)
	l.present(800, 600)
	d[0] = image.Rectangle{}
	l.regions(nil, 0)
	l.present(800, 600)
	current := l.damage(0)
	if current.Full || current.Seq != 2 || current.Scroll != 12 || current.Count != 2 || current.Rects[0].Label != "(7, 12) 9 × 18" ||
		l.total != 3 || l.unchanged != 1 || l.tiled != 1 || l.fallbacks["disabled"] != 2 {
		t.Fatalf("regions %+v, log %+v", current, l)
	}
	if v := l.damage(1); !v.Full || v.Seq != 1 {
		t.Fatal(v)
	}
	d = make([]image.Rectangle, inspectPaintRects+1)
	for i := range d {
		d[i] = image.Rect(i, i, i+1, i+1)
	}
	for range inspectPaintFrames + 1 {
		l.regions(d, 0)
		l.present(1<<15, 1<<14)
	}
	v := l.damage(1)
	if !v.Limited || len(v.Rects) != inspectPaintRects || len(v.Frames) != inspectPaintFrames || v.Seq != l.total || v.Selected != 0 {
		t.Fatal(v)
	}
	for _, r := range v.Rects {
		if r.W < 1 || r.H < 1 || r.X < 0 || r.Y < 0 || r.X+r.W > v.Width || r.Y+r.H > v.Height {
			t.Errorf("unbounded region %+v", r)
		}
	}
}

func TestInspectEngineRepaint(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<div id=box style="width:45px;height:25px;background:teal"></div>`)
	target.waitFor("initial frame", func(d *Doc) bool {
		return d.ds.inspectPaint != nil && d.ds.inspectPaint.total > 0
	})
	target.do(func(d *Doc) {
		d.Document().GetElementByID("box").SetAttribute("style", "width:45px;height:25px;background:orange")
	})
	target.waitFor("partial frame", func(d *Doc) bool {
		v := d.ds.inspectPaint.damage(0)
		return !v.Full && v.Count > 0 && v.Seq > 1 && len(v.Rects) > 0 && v.Rects[0].W < v.Width
	})
	tp := inspectOpenTool(t, target, "paint")
	waitText(t, tp, "repaint breakdown", "Repaint regions")
	ipAct(tp, formWith("op", "enginerow"), nil, "frame=1")
	waitText(t, tp, "earlier repaint", "Full frame")
}

func TestInspectEngineBytecode(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<script>window.calls=0</script>
<script>function price(n){
  window.calls++;
  if(n>0) return n+3;
  return 0;
}
price(10);</script>`)
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=sources")
	waitText(t, tp, "first script", "window.calls=0")
	ipChange(tp, formWith("op", "srcfile"), "script", "2")
	waitText(t, tp, "chosen script", "price(10)")
	ipAct(tp, formWith("op", "engine"), nil, "tool=bytecode")
	waitText(t, tp, "bytecode", "Opcode")
	ipChange(tp, formWith("op", "codefunction"), "function", "1")
	waitText(t, tp, "function instructions", "window.calls++")
	var pc, branch, targetPC int = -1, -1, -1
	tp.do(func(d *Doc) {
		v := d.ds.ipage.insp.snap.Engine.Code
		if v.ID != 2 || v.Function.Index != 1 || v.Function.Name != "price" || v.Function.Params != 1 {
			t.Errorf("selection: %#v", v.Function)
		}
		for _, r := range v.Rows {
			if r.Target >= 0 {
				branch, targetPC = r.PC, r.Target
			}
			if r.Line == 2 {
				pc = r.PC
			}
		}
	})
	if pc < 0 || branch < 0 {
		t.Fatalf("no jump or location: %s", docText(tp))
	}
	ipAct(tp, formWith("op", "enginecode"), nil, fmt.Sprintf("branch=%d", branch))
	waitText(t, tp, "jump", fmt.Sprintf("→ PC %d", targetPC))
	ipAct(tp, formWith("op", "enginecode"), nil, fmt.Sprintf("sourcepc=%d", pc))
	waitText(t, tp, "source link", "Record from line 2")
	tp.do(func(d *Doc) {
		st := d.ds.ipage.insp
		if st.source.id != 2 || st.source.column < 1 || st.debug != nil {
			t.Errorf("wrong source or recording enabled: %+v", st.source)
		}
	})
	if got := evalJS(target, "calls"); got != "1" {
		t.Fatalf("inspection repeated JS: %s", got)
	}
	ipAct(tp, formWith("op", "engine"), nil, "tool=bytecode")
	waitText(t, tp, "reopened listing", "Opcode")
	tp.do(func(d *Doc) {
		v := d.ds.ipage.insp.snap.Engine.Code
		if v.Function.Name != "price" || v.Selected == nil || v.Selected.Line != 2 {
			t.Errorf("missing reverse link from source line: %+v", v)
		}
	})
	ipChange(tp, formWith("op", "codescript"), "script", "1")
	waitText(t, tp, "switched listing", "window.calls=0")
	if strings.Contains(tp.url(), "script=") || strings.Contains(tp.url(), "codefunction") || strings.Contains(tp.url(), "sourcepc=") {
		t.Fatal(tp.url())
	}
}

// Follow a real event handler from a compiled instruction to Sources
// and arm it there. Browsing the listing must leave the handler alone.
func TestInspectEngineBytecodeBreakpoint(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<button id="add">Add</button><script>let total = 0;
function addItem() {
  const next = total + 1;
  total = next;
}
addItem();
document.getElementById("add").addEventListener("click", addItem);</script>`)
	tp := inspectOpenTool(t, target, "bytecode")
	waitText(t, tp, "function", "addItem")
	ipChange(tp, formWith("op", "codefunction"), "function", "1")
	waitText(t, tp, "assignment", "const next")
	pc := -1
	tp.do(func(d *Doc) {
		for _, row := range d.ds.ipage.insp.snap.Engine.Code.Rows {
			if row.Line == 3 {
				pc = row.PC
				break
			}
		}
	})
	if pc < 0 {
		t.Fatal("no instruction for line 3")
	}
	ipAct(tp, formWith("op", "enginecode"), nil, fmt.Sprintf("sourcepc=%d", pc))
	waitText(t, tp, "linked line", "Pause on line 3")
	wantJS(t, target, "total", "1")
	ipAct(tp, formWith("op", "srctrace"), nil, "mode=pause")
	waitText(t, tp, "armed", "Recording enabled")
	defer target.releaseDebugger()
	target.click("add")
	waitText(t, tp, "paused in click handler", "Step into")
	ipAct(tp, formWith("op", "debug"), nil, "cmd=over")
	waitText(t, tp, "next statement", "total = next")
	ipAct(tp, formWith("op", "debug"), nil, "cmd=resume")
	wantJS(t, target, "total", "2")
}

func TestInspectEngineCodeFragments(t *testing.T) {
	t.Parallel()
	row := func(ln, col int) inspectInstruction {
		return inspectInstruction{DebugInstruction: js.DebugInstruction{Line: ln, Column: col}}
	}
	v := inspectCodeView{Rows: []inspectInstruction{row(2, 1004), row(1, 1), row(2, 1), row(3, 3), row(2, 1004)}}
	v.snippets("first\r\n" + strings.Repeat("😀", 500) + "   wanted();" + strings.Repeat("a", 200) + "\u2028  third")
	if v.Rows[0].Point != "wanted" || v.Rows[4].Text != v.Rows[0].Text || v.Rows[1].Text != "first" ||
		strings.Contains(v.Rows[2].Text, "wanted") || v.Rows[3].Text != "  third" {
		t.Fatal(v.Rows)
	}
	for _, r := range v.Rows {
		if r.Before+r.Point+r.After != r.Text {
			t.Errorf("fragment changed text: %+v", r)
		}
	}
	v.Rows = []inspectInstruction{row(1, 6), row(1, 10), row(1, 12)}
	v.snippets("😀 \u202e\x00Δx42 <b")
	if v.Rows[0].Point != "Δx42" || v.Rows[0].Before != "😀 " || v.Rows[1].Point != "" || v.Rows[2].Point != "b" {
		t.Fatal(v.Rows)
	}
}

func TestInspectEngineDiagnostics(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<style>@unknown foo; .test{unsupported-ice:1;zoom:2;width:banana;color:black}</style>
<div id=box class=test style="height:oops;color:red">visible</div>`, func(c *Config) { c.NoTileCache = true })
	target.waitFor("first direct frame", func(d *Doc) bool {
		return d.ds.inspectPaint != nil && d.ds.inspectPaint.total > 0
	})
	tp := inspectOpenTool(t, target, "diagnostics")
	waitText(t, tp, "CSS diagnostics", "unsupported-ice")
	for _, want := range []string{"Direct paint · disabled", "@unknown", "Parsed without effect", "Invalid or unsupported value", "oops", "div#box.test"} {
		if !strings.Contains(docText(tp), want) {
			t.Errorf("missing %s: %s", want, docText(tp))
		}
	}
	target.do(func(d *Doc) {
		s := css.ParseStylesheet("a{private-name:123}", "https://foreign.example/", css.OriginAuthor)
		d.ds.res.SetExtraSheets([]*css.Stylesheet{s})
		d.ds.layoutTree()
		before := d.ds.layouts
		for i := range 3 {
			if i > 0 {
				d.ds.sheetProv = map[*css.Stylesheet]*sheetLoad{s: {provKnown: true, clean: i == 2}}
			}
			found := false
			for _, r := range inspectDiagnose(d).Issues {
				if r.Name == "private-name" {
					found = true
				}
			}
			if found != (i == 2) {
				t.Errorf("sheet access at step %d: %v", i, found)
			}
		}
		if before != d.ds.layouts {
			t.Error("forced layout")
		}
	})
}

func TestInspectEngineBoundary(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<style>div{strange:'<b id=fake>plain</b>'}</style>
<div id="&lt;img src=x&gt;&#x202e;" style="width:7px;background:orange">contents</div>
<iframe srcdoc="<style>body{frame-property:2}</style><div id=frameSecret>text</div>"></iframe>
<input type=password value=passSecret><script>window.count=1; window['<i>hey</i>']=2;</script>`)
	tp := inspectOpenTool(t, target, "layout&op=eval&src=window.count%3D0&row=12")
	waitText(t, tp, "escaped label", "<img src=x>")
	for _, tool := range []string{"layout", "paint", "diagnostics", "bytecode", "gc", "budgets"} {
		if tool != "layout" {
			ipAct(tp, formWith("op", "engine"), nil, "tool="+tool)
		}
		tp.waitFor(tool, func(d *Doc) bool {
			s := d.ds.ipage.insp.snap
			return s.Engine != nil && s.Engine.Tool == tool
		})
		text := docText(tp)
		if strings.Contains(text, "frameSecret") || strings.Contains(text, "passSecret") || strings.Contains(text, "frame-property") || strings.Contains(text, "\u202e") || hasElement(tp, func(n *dom.Node) bool {
			return n.IsHTMLElement("script") || n.IsHTMLElement("img") || n.IsHTMLElement("iframe") || n.IsHTMLElement("i") || n.GetAttr("id") == "fake"
		}) {
			t.Errorf("unexpected text or markup in %s: %s", tool, text)
		}
		tp.do(func(d *Doc) {
			st := d.ds.ipage.insp
			if d.ds.scripting || st.engine.row != 0 || st.debug != nil || st.evalSeq != 0 {
				t.Errorf("unexpected inspector state in %s", tool)
			}
		})
	}
	if got := evalJS(target, "window.count"); got != "1" {
		t.Error("script changed")
	}
	internal := inspectOpenTool(t, tp, "layout")
	waitText(t, internal, "internal guard", "Internal browser pages cannot be inspected")
	internal.do(func(d *Doc) {
		if d.ds.ipage.insp.snap.Engine != nil {
			t.Error("collected internal page")
		}
	})
	q := url.Values{"tab": {"t"}, "view": {"engine"}, "tool": {"https://bad/"}, "row": {"5"}, "op": {"engine"}}
	if inspectTool(q) != "layout" || inspectURL(q) != "about:inspect?tab=t&view=engine" {
		t.Fatal(inspectURL(q))
	}
}

func TestInspectEngineGCWindow(t *testing.T) {
	t.Parallel()
	var m inspectGCMonitor
	now := time.Now()
	m.appendSample(now, 1000, 300, 10*time.Second, time.Second)
	m.appendSample(now.Add(time.Second), 4000, 303, 10*time.Second+1500*time.Microsecond,
		200*time.Microsecond, 500*time.Microsecond, 800*time.Microsecond, time.Second)
	v := m.panel()
	if v.Cycles != 3 || v.Pause != "1.500 ms" || v.Longest != "0.800 ms" || v.Rows[0].Height != 56 || v.Rows[1].Height != 14 || v.Rows[1].Cycles != 0 || v.Rows[0].CycleHeight != 56 ||
		v.Rows[0].StopHeight != 56 || v.Rows[0].Time != "1.0 s" {
		t.Fatal(v)
	}
	m.action("stop")
	m.sample(8000)
	if !m.paused || len(m.samples) != 2 {
		t.Fatal(m)
	}
	m.action("resume")
	m.appendSample(now.Add(4*time.Second), 3000, 350, 13*time.Second, 2*time.Second)
	if v = m.panel(); v.Cycles != 3 || v.Pause != "1.500 ms" || v.Longest != "0.800 ms" {
		t.Fatal("included gap", v)
	}
	for i := range inspectGCSamples {
		m.appendSample(now.Add(time.Duration(i+5)*time.Second), int64(i), int64(351+i), 14*time.Second)
	}
	if v = m.panel(); len(v.Rows) != inspectGCSamples || v.Cycles != inspectGCSamples || v.Rows[len(v.Rows)-1].Time != "1.0 s" || v.Longest != "—" {
		t.Fatal(v)
	}
	m.action("clear")
	if len(m.panel().Rows) != 0 || !m.last.IsZero() {
		t.Fatal(m)
	}
}

// Growing charts must not look like a list of newly inserted controls
// to the internal channel. Its input delay still applies to actual shifts.
func TestInspectEngineGCStableControls(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, "<main>Example</main>")
	tp := inspectOpenTool(t, target, "gc")
	waitText(t, tp, "first sample", "Peak JS estimate")
	tp.do(func(d *Doc) {
		ds := d.ds
		m := &ds.ipage.insp.gc
		shift := ds.ipage.shiftAt
		m.appendSample(m.last.Add(time.Second), 4096, m.cycles+1, m.pause+time.Millisecond, time.Millisecond)
		ds.inspectRender(false)
		if ds.ipage.shiftAt != shift {
			t.Error("sampling rearmed the input delay on stationary controls")
		}
		var rows, visible, bars int
		d.Document().GetElementByID("gc").Walk(func(n *dom.Node) bool {
			if n.IsHTMLElement("tr") && n.Parent.IsHTMLElement("tbody") {
				rows++
				if !n.HasAttribute("hidden") {
					visible++
				}
			}
			if n.IsHTMLElement("span") && n.HasAttribute("title") && !n.HasAttribute("hidden") {
				bars++
			}
			return true
		})
		if rows != inspectGCSamples || visible != len(m.samples) || bars != visible*3 {
			t.Errorf("rows %d visible %d bars %d, samples %d", rows, visible, bars, len(m.samples))
		}
	})
}

func TestInspectEngineGC(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<script>window.data=[1,2]</script>`)
	tp := inspectOpenTool(t, target, "gc")
	waitText(t, tp, "monitor", "Peak JS estimate")
	tp.SetVisible(false)
	var count int
	tp.waitFor("closed sampling interval", func(d *Doc) bool {
		m := &d.ds.ipage.insp.gc
		count = len(m.samples)
		return d.ds.p.hidden && count > 0 && m.last.IsZero()
	})
	tp.SetVisible(true)
	tp.do(func(d *Doc) { d.ds.inspectSnapshot(true) })
	tp.waitFor("fresh baseline on show", func(d *Doc) bool {
		m := &d.ds.ipage.insp.gc
		return len(m.samples) > count && m.samples[count].since.IsZero()
	})
	act := func(cmd string) { ipAct(tp, formWith("op", "enginegc"), nil, "cmd="+cmd) }
	act("stop")
	tp.do(func(d *Doc) {
		if !d.ds.ipage.insp.gc.paused {
			t.Error("not paused")
		}
	})
	act("clear")
	tp.do(func(d *Doc) {
		if len(d.ds.ipage.insp.gc.samples) != 0 {
			t.Error("samples not cleared")
		}
	})
	act("resume")
	waitText(t, tp, "fresh graph", "Peak JS estimate")
	ipAct(tp, formWith("op", "view"), nil, "view=memory")
	waitText(t, tp, "memory", "Heap snapshot")
	tp.do(func(d *Doc) {
		if len(d.ds.ipage.insp.gc.samples) != 0 {
			t.Error("retained samples after leaving")
		}
	})
	ipAct(tp, formWith("op", "engine"), nil, "tool=gc")
	waitText(t, tp, "monitor from memory", "Peak JS estimate")
	tp.do(func(d *Doc) {
		st := d.ds.ipage.insp
		d.ds.ipageRun(url.Values{"op": {"enginegc"}, "cmd": {"stop"}, "document": {strconv.FormatUint(st.document+1, 10)}}, false, nil)
		if st.gc.paused {
			t.Error("accepted a stale command")
		}
	})
}

func TestInspectEngineHold(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<div id=box style="width:172px;height:20px;background:orange">a</div>`)
	tp := inspectOpenTool(t, target, "layout")
	waitText(t, tp, "original box", "172 × 20")
	act := func(cmd string) { ipAct(tp, formWith("op", "enginerow"), nil, cmd) }
	act("cmd=freeze")
	waitText(t, tp, "held layout", "Resume updates")
	target.do(func(d *Doc) {
		d.Document().GetElementByID("box").SetAttribute("style", "width:240px;height:20px;background:green")
	})
	target.waitFor("changed layout", func(d *Doc) bool {
		return d.ds.layoutCurrent() && d.ds.inspectPaint != nil && d.ds.inspectPaint.total > 1
	})
	// The selection still operates on this copy, even as the page changes.
	act("row=2")
	tp.waitFor("selected in held layout", func(d *Doc) bool {
		v := d.ds.ipage.insp.snap.Engine.Tree
		return v.Frozen && v.Selected != nil && v.Selected.ID == 2
	})
	if text := docText(tp); !strings.Contains(text, "172 × 20") || strings.Contains(text, "240 × 20") {
		t.Error(text)
	}
	act("cmd=resume")
	waitText(t, tp, "live again", "240 × 20")
	ipAct(tp, formWith("op", "engine"), nil, "tool=paint")
	waitText(t, tp, "live paint", "Recent repaints")
	target.do(func(d *Doc) {
		// Expire the original full repaint in the renderer's ring.
		l := d.ds.inspectPaint
		for range inspectPaintFrames + 1 {
			l.regions([]image.Rectangle{image.Rect(0, 0, 9, 10)}, 0)
			l.present(800, 600)
		}
	})
	act("frame=1")
	waitText(t, tp, "previous map", "Full frame")
	act("frame=0")
	waitText(t, tp, "current map", "9 × 10")
	act("cmd=freeze")
	waitText(t, tp, "hold until navigation", "Resume updates")
	next := newServer(t, map[string]string{"/next": `<title>Another document</title><div style="width:200px;height:26px;background:blue">b</div>`})
	target.load(next.URL + "/next")
	tp.do(func(d *Doc) { d.ds.inspectSnapshot(true) })
	waitText(t, tp, "new document", "Another document")
	tp.do(func(d *Doc) {
		st := d.ds.ipage.insp
		if st.engine.held != nil || st.snap.Engine.Tree.Frozen || st.snap.Engine.Tree.Damage.Selected != 0 {
			t.Error("old selection survived a different document")
		}
	})
}

func TestInspectEngineBytecodeRefresh(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<script>function twice(a) {
  return a * 2;
}</script>`)
	target.do(func(d *Doc) {
		var first, second inspectSnap
		query := inspectEngineQuery{inspectCodeQuery: inspectCodeQuery{script: 1, function: 1}}
		v := inspectEngineTake(d, "bytecode", query, &first, nil).Code
		if len(v.Functions) < 2 {
			t.Error("missing functions")
			return
		}
		if w := inspectEngineTake(d, "bytecode", query, &second, v).Code; w != v {
			t.Error("static listing rebuilt on the next tick")
		}
	})
	tp := inspectOpenTool(t, target, "bytecode")
	waitText(t, tp, "script", "Script body")
	ipChange(tp, formWith("op", "codefunction"), "function", "1")
	tp.waitFor("selected function", func(d *Doc) bool {
		v := d.ds.ipage.insp.snap.Engine.Code
		return v.Function.Name == "twice"
	})
	if got := evalJS(target, "twice(21)"); got != "42" {
		t.Fatal(got)
	}
	tp.do(func(d *Doc) { d.ds.inspectSnapshot(true) })
	waitText(t, tp, "lazy updates", "return a * 2")
	ipAct(tp, formWith("op", "view"), nil, "view=network")
	tp.waitFor("network", func(d *Doc) bool {
		return d.Document().GetElementByID("network") != nil
	})
	ipAct(tp, formWith("op", "view"), nil, "view=engine")
	waitText(t, tp, "last engine panel", "return a * 2")
}

func TestInspectEngineNoSyntheticActions(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<div style="width:10px">box</div>`)
	tp := inspectOpenTool(t, target, "layout&op=enginerow&cmd=freeze&jump=2")
	waitText(t, tp, "tree", "Layout boxes")
	tp.do(func(d *Doc) {
		st := d.ds.ipage.insp
		if st.engine.row != 0 || st.engine.held != nil {
			t.Error("acted on URL parameters")
		}
		f := findForm(d, formWith("op", "enginerow"))
		if f == nil {
			t.Error("no row form")
			return
		}
		setControls(f, map[string]string{"jump": "2"})
		pastInputDelay(d)
		d.ds.lastActivation = time.Time{}
		d.ds.submitForm(f, nil, false)
	})
	tp.idle()
	tp.do(func(d *Doc) {
		st := d.ds.ipage.insp
		if st.engine.row != 0 || st.engine.held != nil {
			t.Error("accepted submission without activation")
		}
	})
}

func TestInspectEnginePassive(t *testing.T) {
	t.Parallel()
	server := newServer(t, map[string]string{
		"/": `<!doctype html><link rel=stylesheet href=/main.css>
<div id=card>Card</div><script src=/main.js></script>
<script type=module>import {tax} from './tax.js'; window.total = tax(20);</script>
<iframe src=/child></iframe>`,
		"/main.css": `@import "layout.css";
@font-face {font-family:Unused; src:url(unused.woff2)}
.unused{background:url(unused.png);font-family:Unused}
#card{width:137px;height:63px;background:#ffe082;unknown-card:1}`,
		"/layout.css": `.card{unknown-layout:2}`,
		"/main.js": `window.runs = (window.runs || 0) + 1;
Object.defineProperty(window, 'neverRead', {get: function() { window.runs++ }});`,
		"/tax.js": `export function tax(n) { return n + 4; }`,
		"/child":  `<script>window.childOnly = 37</script><div style="unknown-child:3">Child</div>`,
	})
	target := newWebPage(t, func(c *Config) { c.Inspect = fakeInspectHost{} })
	target.load(server.URL + "/")
	if n := evalJS(target, "total"); n != "24" {
		t.Fatal(n)
	}
	before := server.requests()
	tp := inspectOpenTool(t, target, "bytecode")
	waitText(t, tp, "external script", "window.runs")
	for _, c := range []struct{ id, text string }{{"2", "tax(20)"}, {"3", "export function tax"}} {
		ipChange(tp, formWith("op", "codescript"), "script", c.id)
		waitText(t, tp, "module "+c.id, c.text)
		if strings.Contains(docText(tp), "childOnly") {
			t.Error("recorded child script")
		}
	}
	for _, c := range []struct{ tool, text string }{
		{"layout", "137 × 63"}, {"paint", "background=#ffe082"}, {"gc", "Peak JS estimate"},
		{"budgets", "Decoded images"}, {"diagnostics", "unknown-card"},
	} {
		ipAct(tp, formWith("op", "engine"), nil, "tool="+c.tool)
		waitText(t, tp, c.tool, c.text)
	}
	if s := docText(tp); !strings.Contains(s, "unknown-layout") || strings.Contains(s, "unknown-child") {
		t.Errorf("stylesheet selection: %s", s)
	}
	if n := evalJS(target, "runs"); n != "1" {
		t.Errorf("unexpected execution: %s", n)
	}
	if got := server.requests(); !slices.Equal(before, got) {
		t.Errorf("inspection made requests: %v -> %v", before, got)
	}
}

func TestInspectEngineHover(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<div id=card style="width:97px;height:45px">Card</div>`)
	tp := inspectOpenTool(t, target, "layout")
	waitText(t, tp, "layout", "div#card")
	x0, y0, x1, y1 := nodeBox(tp, named("button", "pick", childRef(t, target, "card")), true)
	tp.SendInput(platform.MouseEvent{Kind: platform.MouseMove, X: int((x0 + x1) / 2), Y: int((y0 + y1) / 2)})
	target.waitFor("hovered box", func(d *Doc) bool { return d.ds.inspectMarkRect().W() == 97 })
	ipAct(tp, formWith("op", "engine"), nil, "tool=diagnostics")
	waitText(t, tp, "diagnostics", "CSS compatibility")
	target.waitFor("cleared after leaving layout", func(d *Doc) bool { return d.ds.inspectMark == nil })
}
