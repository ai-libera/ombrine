package engine

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestInspectSourceViewLines(t *testing.T) {
	t.Parallel()
	sources := []inspectSource{
		{Text: "ignored"},
		{Name: "app.js", Text: "a\rb\r\nc\nd\u2028e\u2029"},
	}
	d := inspectSourceView(sources, 2, 3, "", 0)
	if d.Name != "app.js" || d.Total != 6 || len(d.Lines) != 6 || d.Prev != 0 || d.Next != 0 {
		t.Fatalf("lines: %+v", d)
	}
	for i, text := range []string{"a", "b", "c", "d", "e", ""} {
		l := d.Lines[i]
		if l.ID != 2 || l.Line != i+1 || l.Text != text || l.Selected != (i == 2) {
			t.Fatalf("row %d: %+v", i, l)
		}
	}
	if empty := inspectSourceView(nil, 1, 1, "", 1); empty.ID != 0 || empty.Total != 0 || len(empty.Lines) != 0 {
		t.Fatalf("empty: %+v", empty)
	}
}

func TestInspectSourceViewSearch(t *testing.T) {
	t.Parallel()
	sources := []inspectSource{
		{Name: "app.js", Text: "foo\nİ😀foo.*() foo.*()"},
		{Name: "lib\u202e.js", Text: "Foo.*()\x00\u202e<b>\xff"},
	}
	d := inspectSourceView(sources, 2, 1, "fOO.*()", 0)
	if len(d.Matches) != 2 || d.More {
		t.Fatalf("search: %+v", d.Matches)
	}
	a, b := d.Matches[0], d.Matches[1]
	// İ lowercases to the single byte i. The emoji takes two UTF-16 units.
	if a.ID != 1 || a.Line != 2 || a.Column != 4 || a.Selected {
		t.Fatalf("first: %+v", a)
	}
	if b.ID != 2 || b.Line != 1 || b.Column != 1 || !b.Selected || b.Name != "lib.js" || b.Text != "Foo.*()<b>�" || d.Name != b.Name || d.Lines[0].Text != b.Text {
		t.Fatalf("second: %+v", b)
	}
}

func TestInspectSourceViewLongLine(t *testing.T) {
	t.Parallel()
	prefix := strings.Repeat("😀", 1024)
	sources := []inspectSource{{Text: prefix + "debugger;" + prefix + "needle"}}
	traceColumn := 2*1024 + 1
	d := inspectSourceView(sources, 1, 1, "needle", traceColumn)
	row := d.Lines[0]
	if row.Column != traceColumn || !strings.Contains(row.Text, "debugger;") || len(row.Text) > 1024+6 || !utf8.ValidString(row.Text) {
		t.Fatalf("trace preview: %+v", row)
	}
	if len(d.Matches) != 1 || !strings.HasSuffix(d.Matches[0].Text, "needle") || len(d.Matches[0].Text) > 512+6 {
		t.Fatalf("match: %+v", d.Matches)
	}
	d = inspectSourceView(sources, 1, 1, "needle", 0)
	if !strings.HasSuffix(d.Lines[0].Text, "needle") || d.Lines[0].Column != d.Matches[0].Column {
		t.Fatalf("selected hit: %+v", d.Lines[0])
	}
}

func TestInspectSourceViewBounds(t *testing.T) {
	t.Parallel()
	sources := []inspectSource{{Text: strings.Repeat("a\n", 250), Truncated: true}}
	seen := 0
	line := 0
	for {
		d := inspectSourceView(sources, 100, line, "a", 0)
		if !d.Truncated || !d.More || d.ID != 1 || len(d.Matches) != inspectSourceMatches || len(d.Lines) > inspectSourcePage || d.Total != 251 {
			t.Fatalf("bounds at %d: %+v", line, d)
		}
		if d.Lines[0].Line > seen+1 || (d.Prev == 0) != (line == 0) || d.Prev >= d.Line {
			t.Fatalf("gap at %d: prev=%d seen=%d first=%d", line, d.Prev, seen, d.Lines[0].Line)
		}
		seen = d.Lines[len(d.Lines)-1].Line
		if d.Next == 0 {
			break
		}
		if d.Next <= d.Line || d.Next > d.Total {
			t.Fatalf("next=%d at line %d", d.Next, d.Line)
		}
		line = d.Next
	}
	if seen != 251 {
		t.Fatalf("last line %d", seen)
	}
	d := inspectSourceView(sources, 1, 10000000, strings.Repeat("€", 100), 0)
	if d.Line != 251 || len(d.Query) > inspectSourceQueryBytes || !utf8.ValidString(d.Query) {
		t.Fatalf("out of range: %+v", d)
	}
}
