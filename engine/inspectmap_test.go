package engine

import (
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
