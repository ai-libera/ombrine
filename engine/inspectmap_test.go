package engine

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"browser/js"
)

// A short TypeScript example with Babel's mappings for the first three
// generated lines. Tabs and type annotations can shift both lines and
// columns. Only the JavaScript below will run.
const inspectMapSampleJS = `function handleAdd() {
  const index = buffers.length;
  const ink = palette[index];
  window.color = ink;
}
const buffers = [];
const palette = ['amber'];`

const inspectMapSample = `{
  "version":3,
  "file":"bundle.js",
  "names":["handleAdd","index","buffers","length","ink","palette"],
  "sources":["press.ts"],
  "sourcesContent":["type Sample = {\n  number: number;\n  ink: string;\n  layout: { cropped: boolean };\n};\n\nfunction handleAdd(): void {\n  const index: number = buffers.length;\n  const ink: string = palette[index];\n  window.color = ink;\n}"],
  "mappings":"AAMA,SAASA,SAAS,GAAS;EACzB,MAAMC,KAAa,GAAGC,OAAO,CAACC,MAAM;EACpC,MAAMC,GAAW,GAAGC,OAAO,CAACJ,KAAK,CAAC"
}`

func inspectMapTestSource(text string) inspectSource {
	return inspectSource{
		Name: "bundle.js", Text: text, Size: len(text), SourceID: js.DebugSourceID("bundle.js", text),
	}
}

func TestInspectMapLocations(t *testing.T) {
	t.Parallel()
	m, issue := decodeInspectMap([]byte(inspectMapSample), inspectMapSampleJS, fullInspectMapBudget())
	if issue != inspectMapOK {
		t.Fatalf("cannot read type annotation map, issue %d", issue)
	}
	for _, query := range []struct{ line, col, orig, origCol int }{
		{1, 1, 7, 1}, {2, 17, 8, 25}, {3, 0, 9, 3}, {3, 15, 9, 23}, {3, 16, 9, 23}, {3, 23, 9, 31},
	} {
		got, ok := m.original(query.line, query.col)
		if !ok || got.file != 0 || got.srcLine != query.orig || got.srcColumn != query.origCol {
			t.Errorf("generated %d:%d mapped to %+v", query.line, query.col, got)
		}
	}
	if _, ok := m.original(3, 1); ok {
		t.Error("mapping leaked through leading whitespace")
	}
	if _, ok := m.original(4, 1); ok {
		t.Error("mapping carried to another line")
	}
	row, ok := m.originalLine(0, 9)
	if !ok || m.points[row.first].line != 3 || m.points[row.first].column != 3 || row.split || m.sharedLine(m.points[row.first]) {
		t.Errorf("wrong reverse location %+v", row)
	}
	if _, ok := m.originalLine(0, 1); ok {
		t.Error("TypeScript type declaration should be unmapped")
	}
}

func TestInspectMapCoverage(t *testing.T) {
	t.Parallel()
	decode := func(data, generated string) *inspectSourceMap {
		t.Helper()
		m, issue := decodeInspectMap([]byte(data), generated, fullInspectMapBudget())
		if issue != inspectMapOK {
			t.Fatalf("issue %d parsing %s", issue, data)
		}
		return m
	}
	m := decode(`{"version":3,"sources":["x"],"sourcesContent":["a\r\nb"],"mappings":"AAAA,C,CACA;AAAA"}`, "abc\nx")
	if _, ok := m.original(1, 2); ok {
		t.Error("one-field segment did not end previous mapping")
	}
	ref, ok := m.originalLine(0, 2)
	if !ok || !ref.split || !m.sharedLine(m.points[ref.first]) || m.files[0].Text[ref.start:ref.end] != "b" {
		t.Errorf("shared/generated range mismatch %+v", ref)
	}
	m = decode(`{"version":3,"sourceRoot":"src/","sources":["a.ts","missing.ts","b.ts"],"sourcesContent":["a",null,"b"],"mappings":"AAAA,CCAA;ACAA;AFAA"}`, "ab\nc\nd")
	if _, ok := m.original(1, 2); ok {
		t.Error("missing embedded source should have no preview")
	}
	if p, ok := m.original(2, 1); !ok || p.file != 2 || m.files[p.file].Name != "src/b.ts" {
		t.Errorf("source index not carried across lines, got %+v", p)
	}
	if p, ok := m.original(3, 1); !ok || p.file != 0 {
		t.Errorf("negative file delta lost, got %+v", p)
	}
	m = decode(`{"version":3,"sources":["x"],"sourcesContent":["😀x"],"mappings":"EAAE,FAAF"}`, "😀x")
	if p, ok := m.original(1, 3); !ok || p.srcColumn != 3 {
		t.Errorf("UTF-16 column mismatch %+v", p)
	}
	if p, ok := m.original(1, 1); !ok || p.srcColumn != 1 {
		t.Errorf("relative generated column mismatch %+v", p)
	}
}

func TestInspectMapInvalid(t *testing.T) {
	t.Parallel()
	const simple = `{"version":3,"sources":["a.ts"],"sourcesContent":["a"],"mappings":"AAAA"}`
	b := fullInspectMapBudget()
	for _, mappings := range []string{
		"", "A", "A!", "AA", "AAA", "AAAAAA", "AAAA,",
		"AAAA,,AAAA", "AAAAA", "DAAA", "ACAA", "AACA", "AAAE", "EAAA", ";AAAA",
		"BBAA", "ggggggA", "ggg", "A/////A", "A/////B",
	} {
		data := strings.Replace(simple, "AAAA", mappings, 1)
		if m, issue := decodeInspectMap([]byte(data), "a", b); m != nil || issue == inspectMapOK {
			t.Errorf("accepted malformed mapping %q", mappings)
		}
	}
	for _, bad := range []string{
		"{}", "{", "null", simple + simple, strings.Replace(simple, "3", "2", 1),
		strings.Replace(simple, `["a"]`, "[null]", 1), strings.Replace(simple, `["a"]`, "[]", 1),
		`{"sections":[],` + simple[1:], `{"extra":` + strings.Repeat("[", 17) + strings.Repeat("]", 17) + "," + simple[1:],
		`{"extra":[` + strings.Repeat("0,", 17000) + "0]," + simple[1:],
	} {
		if m, issue := decodeInspectMap([]byte(bad), "a", b); m != nil || issue == inspectMapOK {
			t.Errorf("accepted invalid map %q", bad[:min(128, len(bad))])
		}
	}
	for _, budget := range []inspectMapBudget{{1, 1, 1}, {100, 0, 1}, {100, 1, 0}} {
		if m, issue := decodeInspectMap([]byte(simple), "a", budget); m != nil || issue != inspectMapFull {
			t.Errorf("ignored budget %+v", budget)
		}
	}
	for _, data := range []string{
		strings.Repeat(" ", inspectMapBytes+1),
		strings.Replace(simple, "AAAA", strings.Repeat("AAAA,", inspectMapSegments)+"AAAA", 1),
	} {
		if m, issue := decodeInspectMap([]byte(data), "a", b); m != nil || issue != inspectMapFull {
			t.Error("input cap not applied")
		}
	}
}

func TestInspectInlineMap(t *testing.T) {
	t.Parallel()
	raw := []byte(inspectMapSample)
	base := base64.StdEncoding.EncodeToString(raw)
	for _, directive := range []string{
		"//# sourceMappingURL=data:application/json;base64," + base,
		"//@ sourceMappingURL=data:application/json;charset=utf-8;base64," + base,
		"/*# sourceMappingURL=data:application/json," + url.PathEscape(inspectMapSample) + " */",
	} {
		src := inspectMapTestSource(inspectMapSampleJS + "\r\n " + directive + "\n")
		st := inspectDoc{snap: inspectSnap{Sources: []inspectSource{src}}}
		panel := st.sourcePanel()
		if !panel.Attached || len(panel.Choices) != 2 || panel.Choices[1].Name != "press.ts" {
			t.Fatalf("missing original file for directive %.50s", directive)
		}
		loc, ok := st.authoredLocation(src.SourceID, 3, 15)
		if !ok || loc.Line != 9 || loc.Column != 23 || !strings.Contains(loc.Text, "ink: string") || loc.ID != panel.Choices[1].ID {
			t.Fatalf("wrong authored location %+v", loc)
		}
		if !st.openSource(src.SourceID, 3, 15) {
			t.Fatal("cannot open mapped location")
		}
		panel = st.sourcePanel()
		if !panel.Original || !panel.CanTrace || panel.Line != 9 || panel.GeneratedLine != 3 {
			t.Fatalf("wrong selected location: %+v", panel)
		}
		before := st.maps[src.SourceID].decoded
		next := inspectMapTestSource("var another = true")
		st.snap.Sources = append(st.snap.Sources, next)
		st.source.view = nil
		if panel = st.sourcePanel(); panel.ID != loc.ID || !panel.Original || before != st.maps[src.SourceID].decoded {
			t.Fatalf("source selection or cache lost when a script was appended")
		}
		if _, ok := st.authoredLocation(next.SourceID, 3, 15); ok {
			t.Error("used an old map for changed JavaScript")
		}
		if !st.openSource(src.SourceID, 4, 1) || st.source.id != 1 || st.source.line != 4 {
			t.Error("no generated fallback for an unmapped frame")
		}
	}
	for _, ref := range []string{"data:application/json;base64,?", "data:application/json,%xy", "data:text/html;base64," + base, "/missing.map"} {
		if _, ok := inspectInlineMap(ref); ok {
			t.Error("unexpected inline map")
		}
	}
}

func TestInspectMapSelection(t *testing.T) {
	t.Parallel()
	src := inspectMapTestSource(inspectMapSampleJS)
	st := inspectDoc{document: 2, snap: inspectSnap{Sources: []inspectSource{src}, Scripting: true}}
	st.sourcePanel()
	q := url.Values{
		"op": {"srcmap"}, "view": {"sources"}, "script": {"1"}, "document": {"1"},
		"mapCommand": {"edit"}, "mapJSON": {inspectMapSample},
	}
	st.sourceMapAction(q)
	if st.source.mapEditing {
		t.Fatal("accepted a stale document")
	}
	q.Set("document", "2")
	q.Set("mapCommand", "apply")
	st.sourceMapAction(q)
	if st.maps[src.SourceID].decoded != nil {
		t.Fatal("map accepted before the editor was opened")
	}
	q.Set("mapCommand", "edit")
	st.sourceMapAction(q)
	q.Set("mapCommand", "apply")
	q.Set("script", "2")
	st.sourceMapAction(q)
	if st.maps[src.SourceID].decoded != nil {
		t.Fatal("map accepted for a different script")
	}
	q.Set("script", "1")
	st.sourceMapAction(q)
	panel := st.sourcePanel()
	if !panel.Original || panel.Line != 7 || !panel.Manual {
		t.Fatal("manual map not selected")
	}
	q.Set("mapCommand", "generated")
	q.Set("script", strconv.Itoa(panel.ID))
	st.sourceMapAction(q)
	panel = st.sourcePanel()
	if panel.ID != 1 || panel.Line != 1 || panel.Original {
		t.Fatal("generated source not selected")
	}
	q.Set("script", "1")
	q.Set("mapCommand", "edit")
	st.sourceMapAction(q)
	q.Set("mapCommand", "apply")
	q.Set("mapJSON", "{")
	st.sourceMapAction(q)
	panel = st.sourcePanel()
	if !panel.Invalid || !panel.Attached || !panel.Editing {
		t.Fatal("invalid replacement discarded the existing map")
	}
	q.Set("mapCommand", "cancel")
	st.sourceMapAction(q)
	q.Set("mapCommand", "remove")
	st.sourceMapAction(q)
	if st.sourcePanel().Attached {
		t.Fatal("pasted map not removed")
	}
}

func TestInspectMapDisplayOnly(t *testing.T) {
	t.Parallel()
	type input struct {
		Version                 int
		Sources, SourcesContent []string
		Mappings                string
	}
	data, err := json.Marshal(input{3, []string{"<b>\u202eFile"}, []string{"<b>\u202eOriginal</b>"}, "AAAA"})
	if err != nil {
		t.Fatal(err)
	}
	src := inspectMapTestSource("a\n//# sourceMappingURL=data:application/json;base64," + base64.StdEncoding.EncodeToString(data))
	st := inspectDoc{snap: inspectSnap{Sources: []inspectSource{src}}}
	got, ok := st.authoredLocation(src.SourceID, 1, 1)
	if !ok || got.Name != "<b>File" || got.Text != "<b>Original</b>" {
		t.Errorf("display text not cleaned: %+v", got)
	}
}
