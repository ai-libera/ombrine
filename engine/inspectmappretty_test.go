package engine

import (
	"net/url"
	"strings"
	"testing"

	"browser/js"
)

func TestInspectMapPretty(t *testing.T) {
	t.Parallel()
	const raw = `function pick(n){const t='😀;{}';const y=n/2;return y;}pick(2);`
	const want = `function pick(n){
  const t='😀;{}';
  const y=n/2;
  return y;
}
pick(2);`
	v := inspectPrettySource(raw)
	if v == nil || v.text != want || len(v.rows) != 6 {
		t.Fatalf("formatted script = %+v", v)
	}
	for i, row := range v.rows {
		if row.line != 1 || !v.shared(i+1) {
			t.Errorf("wrong generated location for row %d: %+v", i+1, row)
		}
	}
	col := byteToUTF16(raw, strings.Index(raw, "const y")) + 1
	if line, column := v.generated(3, 0); line != 1 || column != col {
		t.Errorf("wrong original position %d:%d, want 1:%d", line, column, col)
	}
	if line, column := v.display(1, col+6); line != 3 || column != 9 {
		t.Errorf("wrong formatted position %d:%d", line, column)
	}
}

func TestInspectMapPrettyPreservesText(t *testing.T) {
	t.Parallel()
	literals := []string{
		`"escaped \" ; }"`,
		`'unmodified \u00fc ; {'`,
		`/[};/]+\/{2}/g`,
		"`line 1\nline 2 ${nested({x: `${y};`})}`",
		`/* multiple
lines; } */ true`,
	}
	script := "#!/usr/bin/env ombrine\r\nfunction x(){// skip these tokens ; }\u2028"
	for _, lit := range literals {
		script += "x=" + lit + ";"
	}
	script += "for(let i=0;i<10;i++){x+=i;}x=x.return/2;return /;{1}/.test(x);}\n//# sourceMappingURL=./here.map"
	v := inspectPrettySource(script)
	if v == nil {
		t.Fatal("failed to format a script with literals and comments")
	}
	for _, lit := range append(literals, "#!/usr/bin/env ombrine\r\n", "for(let i=0;i<10;i++)", "// skip these tokens ; }\u2028", "x.return/2", "return /;{1}/.test(x)", "//# sourceMappingURL=./here.map") {
		if !strings.Contains(v.text, lit) {
			t.Errorf("changed %q in %q", lit, v.text)
		}
	}
	for line, text := range inspectSourceLines(v.text) {
		if got := v.rowText(line); got != text {
			t.Errorf("formatted line %d = %q, want %q", line, got, text)
		}
	}
	for line, text := range inspectSourceLines(script) {
		for i := range text {
			column := byteToUTF16(text, i) + 1
			r, c := v.display(line, column)
			if l, col := v.generated(r, c); l != line || col != column {
				t.Fatalf("position %d:%d displayed at %d:%d maps back to %d:%d", line, column, r, c, l, col)
			}
		}
	}
}

func TestInspectMapPrettyLimits(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{
		"", "if(x){x++;", "function f(){a;/*", "x();a='bad;", "a();if(x)/a/.test(y);",
		"outer: while(true){break outer\n/[;]/.test('x')}",
		"function f(){return g()/2;}", "x();a=`incomplete ${x;", "a();x=[);", "x();\xff",
		"x();<!-- comments", "x();" + strings.Repeat(" ", inspectPrettyBytes),
		"x();v=" + strings.Repeat("2_", 3000) + "0n;",
		strings.Repeat("(", inspectPrettyDepth+1) + "b" + strings.Repeat(")", inspectPrettyDepth+1),
		strings.Repeat("a+", inspectPrettyTokens/2) + "b;", strings.Repeat(";", inspectPrettyLines+1),
	} {
		if v := inspectPrettySource(raw); v != nil {
			t.Errorf("formatted unsupported input %.80q", raw)
		}
	}
}

func TestInspectMapPrettyPanel(t *testing.T) {
	t.Parallel()
	const raw = `function twice(n){const result=n*2;return result;}`
	target := inspectEngineTarget(t, "<script>"+raw+"</script>")
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=sources")
	waitText(t, tp, "format button", "Pretty-print")
	ipAct(tp, formWith("op", "srcmap"), nil, "mapCommand=pretty")
	waitText(t, tp, "generated line warning", "Breakpoints apply to the entire generated line")
	ipAct(tp, formWith("op", "srcsearch"), map[string]string{"term": "return result"}, "")
	ipAct(tp, formWith("op", "srcmatch"), nil, "match=0")
	waitText(t, tp, "formatted selection", "Pause on line 3")
	tp.do(func(d *Doc) {
		st := d.ds.ipage.insp
		i, line, col := st.generatedSource(st.source.id, st.source.line, st.source.column)
		if i != 1 || line != 1 || col != 1+strings.Index(raw, "return result") || st.snap.Sources[0].Text != raw {
			t.Errorf("wrong generated position %d, %d:%d", i, line, col)
		}
	})
	ipAct(tp, formWith("op", "srcmap"), nil, "mapCommand=raw")
	waitText(t, tp, "raw selection", "Pause on line 1")
	if !strings.Contains(docText(tp), raw) {
		t.Error("formatted display changed generated source")
	}
	ipAct(tp, formWith("op", "srcmap"), nil, "mapCommand=pretty")
	waitText(t, tp, "reformatted selection", "Pause on line 3")
	ipAct(tp, formWith("op", "engine"), nil, "tool=bytecode")
	waitText(t, tp, "bytecode", "twice")
	tp.do(func(d *Doc) {
		q := d.ds.ipage.insp.engine.inspectCodeQuery
		if q.script != 1 || q.location != 1+strings.Index(raw, "return result") {
			t.Errorf("wrong bytecode request %+v", q)
		}
	})
	wantJS(t, target, "twice(4)", "8")
}

func TestInspectMapPrettyBreakpoint(t *testing.T) {
	t.Parallel()
	const raw = `function twice(n){const result=n*2;return result;}`
	target := inspectEngineTarget(t, "<script>"+raw+"</script>")
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=sources")
	defer target.releaseDebugger()
	waitText(t, tp, "format action", "Pretty-print")
	ipAct(tp, formWith("op", "srcmap"), nil, "mapCommand=pretty")
	waitText(t, tp, "formatted", "Show unformatted")
	inspectArmLine(t, tp, 3, "")
	waitText(t, tp, "bound to raw line", "Breakpoint on line 1")
	target.Eval("window.out = twice(4)")
	inspectWaitForPause(t, tp, 0, 1)
	var expected int
	tp.do(func(d *Doc) {
		st := d.ds.ipage.insp
		if st.source.pretty == nil {
			t.Error("formatted display lost while arming")
			return
		}
		expected, _ = st.source.pretty.display(1, st.pause.Column)
		data := inspectPageData{View: "debug"}
		st.pauseData(&data)
		if !data.Formatted || data.Display == nil || data.Display.Line != expected || data.Display.Text != st.source.pretty.rowText(expected) ||
			len(data.Frames) == 0 || data.Frames[0].Line != expected || data.Trace.Line != 1 {
			t.Error("selected code or call stack did not follow the formatted script")
		}
	})
	waitText(t, tp, "formatted debugger", "Formatted source")
	if strings.Contains(docText(tp), raw) {
		t.Error("the unformatted bundle obscures the selected statement")
	}
	ipAct(tp, formWith("op", "debug"), nil, "cmd=source")
	waitText(t, tp, "formatted pause", "Show unformatted")
	tp.do(func(d *Doc) {
		panel := d.ds.ipage.insp.sourcePanel()
		if panel.GeneratedLine != 1 || panel.Line != expected || !panel.Shared {
			t.Errorf("opened formatted line %d, want %d", panel.Line, expected)
		}
		for _, row := range panel.Lines {
			if !row.Breakpoint {
				t.Errorf("shared line %d missing breakpoint marker", row.Line)
			}
		}
	})
	ipAct(tp, formWith("op", "debugbar"), nil, "cmd=resume")
	wantJS(t, target, "out", "8")
}

func TestInspectMapSplitLine(t *testing.T) {
	t.Parallel()
	const data = `{"version":3,"sources":["x"],"sourcesContent":["a\r\nb"],"mappings":"AAAA,C,CACA;AAAA"}`
	src := inspectMapTestSource("abc\nx")
	m, issue := decodeInspectMap([]byte(data), src.Text, fullInspectMapBudget())
	if issue != inspectMapOK {
		t.Fatal(issue)
	}
	st := inspectDoc{snap: inspectSnap{Scripting: true, Sources: []inspectSource{src}}, maps: inspectSourceMaps{src.SourceID: {decoded: m}}}
	if !st.openSource(src.SourceID, 2, 1) {
		t.Fatal("cannot open source")
	}
	panel := st.sourcePanel()
	if panel.GeneratedLine != 2 || panel.Line != 2 || panel.Shared || panel.Split {
		t.Error("lost precise pause on the second generated line")
	}
	st.points = []js.DebugBreakpoint{{SourceID: src.SourceID, Line: 2}}
	st.markSourcePoints(panel.Lines)
	if panel.Lines[0].Breakpoint || !panel.Lines[1].Breakpoint {
		t.Error("split line marker missing")
	}
	st.sourceAction(nil, url.Values{"op": {"srcline"}, "line": {"2"}, "view": {"sources"}})
	panel = st.sourcePanel()
	if !panel.Split || !panel.Shared || panel.GeneratedLine != 1 {
		t.Error("manually selecting an ambiguous line did not show a warning")
	}
	st.points[0].Line = 1
	st.markSourcePoints(panel.Lines)
	if !panel.Lines[0].Breakpoint || !panel.Lines[1].Breakpoint {
		t.Error("shared breakpoint markers missing")
	}
}

func TestInspectMapBudgetAfterReload(t *testing.T) {
	t.Parallel()
	prev := inspectMapTestSource("old")
	src := inspectMapTestSource(inspectMapSampleJS)
	st := inspectDoc{snap: inspectSnap{Sources: []inspectSource{src}}, maps: inspectSourceMaps{prev.SourceID: {manual: true, decoded: &inspectSourceMap{bytes: inspectMapTotal}}}}
	if _, issue := st.decodeSourceMap([]byte(inspectMapSample), src); issue != inspectMapOK || len(st.maps) != 0 {
		t.Error("obsolete map used up the budget after a reload")
	}
}
