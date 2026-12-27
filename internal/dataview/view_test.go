package dataview

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func open(s, ct string) *View {
	return Open([]byte(s), ct, "", nil, false, func() bool { return false })
}

func TestJSON(t *testing.T) {
	v := open("\ufeff"+`{"items":[-0,1e400,9007199254740993,{"name":"\ud800"}],"a":2,"\u0061":3}`, "application/json")
	if v.issue != "" || len(v.rows) != 9 || !v.rows[7].warn || !v.rows[8].warn {
		t.Fatalf("%s %#v", v.issue, v.rows)
	}
	v.Act("expand", "", "")
	v.Act("row:6", "", "")
	if v.Copy(true) != "$.items[3].name" || v.Copy(false) != `"\ud800"` {
		t.Fatal(v.Copy(true), v.Copy(false))
	}
	v.Act("filter", "NAME", "")
	if !strings.Contains(v.Output(), "<mark>name</mark>") {
		t.Fatal(v.Output())
	}
	if !strings.Contains(v.pretty, "-0,\n    1e400,\n    9007199254740993") {
		t.Fatal(v.pretty)
	}
	v.Act("collapse", "", "")
	if len(v.visible) != 1 {
		t.Fatal(v.visible)
	}
	v.Act("depth", "", "1")
	if len(v.visible) != 4 {
		t.Fatal(v.visible)
	}
	if v.Act("ArrowDown:0", "", "") != "dv-1" {
		t.Fatal(v.selected)
	}
}
func TestGolden(t *testing.T) {
	v := open(`{"x":"</pre><script>"}`, "application/json")
	v.Act("pretty", "", "")
	want := `<div role="status">1 / 1 </div><pre><span>{
  &#34;x&#34;: &#34;&lt;/pre&gt;&lt;script&gt;&#34;
}</span></pre>`
	if got := v.Output(); got != want {
		t.Fatal(got)
	}
}
func TestFallback(t *testing.T) {
	for s, issue := range map[string]string{"while(1);[]": "xssi", ")]}'\n[]": "xssi", "[1,]": "error", "{}{}": "error", "": "error", "[": "error", strings.Repeat("[", 100000): "limit", strings.Repeat("0,", 1000000): "error", "[" + strings.Repeat("1,", 999999) + "1]": "limit", strings.Repeat("a", maxField+1): "limit"} {
		v := open(s, "application/json")
		if v.issue != issue || v.mode != "raw" || len(v.HTML()) > 100000 {
			t.Fatalf("%d: %s", len(s), v.issue)
		}
	}
	body := bytes.Repeat([]byte("x"), 50<<20)
	body[0] = '"'
	body[len(body)-1] = '"'
	if Open(body, "application/json", "", nil, false, func() bool { return false }).issue != "limit" {
		t.Fatal("large string")
	}
}
func TestLines(t *testing.T) {
	if v := open("1\n2\n", "application/x-ndjson"); v.issue != "" || len(v.rows) != 3 {
		t.Fatal(v.issue)
	}
}
func FuzzPreview(f *testing.F) {
	for _, s := range []string{"[]", `{"a":1}`, "[1,", "null", "\xff"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		for _, ct := range []string{"application/json", "application/x-ndjson", "text/csv", "application/xml"} {
			v := open(s, ct)
			v.HTML()
			if v.issue == "" {
				v.Act("filter", "a", "")
				v.Output()
			}
		}
	})
}

func BenchmarkOpen(b *testing.B) {
	for _, mb := range []int{1, 10, 100} {
		b.Run(fmt.Sprint(mb), func(b *testing.B) {
			data := bytes.Repeat([]byte(" "), mb<<20)
			copy(data, `{"x":9007199254740993}`)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				Open(data, "application/json", "", nil, false, func() bool { return false }).HTML()
			}
		})
	}
}

func TestPreviewBounds(t *testing.T) {
	s := "[" + strings.Repeat("0,", 200) + "1]"
	v := open(s, "application/json")
	v.Act("End:0", "", "")
	if v.Copy(true) != "$[200]" || strings.Count(v.Output(), `role="treeitem"`) > pageSize {
		t.Fatal(v.Output())
	}
	v = open(`"`+strings.Repeat("ß", 5000)+`END"`, "application/json")
	v.Act("filter", "end", "")
	if !strings.Contains(v.Output(), "<mark>END</mark>") {
		t.Fatal(v.Output())
	}
	v.Act("raw", "", "")
	a := v.Output()
	v.Act("next", "", "")
	if strings.Contains(a+v.Output(), "�") {
		t.Fatal("split UTF-8 sequence")
	}
	if v = Open([]byte(s), "application/json", "", nil, false, func() bool { return true }); v.mode != "raw" {
		t.Fatal("cancel")
	}
}

func TestViewerFilterRunes(t *testing.T) {
	for _, q := range []string{strings.Repeat("日", 50), strings.Repeat("Ж", 128)} {
		for ct, body := range map[string]string{
			"application/json": `{"s":"` + q + `"}`,
			"text/xml":         "<s>" + q + "</s>",
			"text/csv":         "s,id\n" + q + ",1",
		} {
			v := open(body, ct)
			v.Act("filter", q, "")
			if !strings.Contains(v.Output(), "<mark>"+q+"</mark>") {
				t.Errorf("%s: missed %d-byte match", ct, len(q))
			}
			v.Act("filter", strings.Repeat("Ж", 129), "")
			if v.query != strings.Repeat("ж", 128) {
				t.Errorf("%s: bad cutoff", ct)
			}
		}
	}
}

func TestViewerTableFocus(t *testing.T) {
	v := open("name,id\na,1", "text/csv")
	for range 2 {
		id := v.Act("col:1", "", "")
		if id != "dv-col-1" || !strings.Contains(v.Output(), `id="dv-col-1" data-action="col:1"`) || v.table.col != 1 {
			t.Error("lost heading focus")
		}
		v.Act("cell:1:1", "", "")
		if !strings.Contains(v.HTML(), "button[aria-pressed=true]") {
			t.Error("no selection highlight")
		}
		v.Act("header", "", "")
	}
}
