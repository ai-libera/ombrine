package dataview

import (
	"strings"
	"testing"
)

func TestCSV(t *testing.T) {
	v := open("\ufeffname,n\r\n\"a,\nb\",010\r\n=SUM(A1),2\r\n@x,+a,z\r\n", "text/csv")
	if v.issue != "" || !v.table.header || !strings.Contains(v.Output(), "Uneven row") {
		t.Fatal(v.HTML())
	}
	v.Act("cell:1:0", "", "")
	if v.Copy(false) != "a,\nb" {
		t.Fatal(v.Copy(false))
	}
	v.Act("cell:2:0", "", "")
	if v.Copy(false) != "=SUM(A1)" || v.Copy(true) != "$[2][0]" {
		t.Fatal(v.Copy(false))
	}
	v.Act("cell:1:1", "", "")
	v.Act("number", "", "")
	if v.table.order[0] != 2 || v.Copy(false) != "010" {
		t.Fatal(v.table.order)
	}
	v.Act("text", "", "")
	if v.table.order[0] != 3 {
		t.Fatal(v.table.order)
	}
	v.Act("filter", "sum", "")
	if len(v.table.order) != 1 || !strings.Contains(v.Output(), "<mark>SUM</mark>") {
		t.Fatal(v.Output())
	}
	v.Act("header", "", "")
	if v.table.header {
		t.Fatal("header")
	}
	for _, s := range []string{"a,b\n1,\"broken", strings.Repeat(",", 128), strings.Repeat("x", maxField+1)} {
		if open(s, "text/csv").mode != "raw" {
			t.Fatal(len(s))
		}
	}
}
func TestTSV(t *testing.T) {
	for _, s := range []string{"a\tb", "\xff\xfea\x00\t\x00b\x00", "\xfe\xff\x00a\x00\t\x00b"} {
		v := open(s, "text/tab-separated-values")
		if v.table == nil || v.table.cell(0, 1) != "b" {
			t.Fatal(v.HTML())
		}
	}
	if open("a;b", "text/csv").table.cols != 2 {
		t.Fatal("delimiter")
	}
}

func TestViewerLargeUTF8Table(t *testing.T) {
	const row = "日本語,1\n"
	// Byte 1023 starts 本, splitting it across the sniff boundary.
	body := []byte(strings.Repeat(row, maxBytes/len(row)+1))
	v := Open(body, "text/csv", "", nil, false, nil)
	for page := 0; page < 2; page++ {
		if !strings.Contains(v.Output(), row) {
			t.Errorf("lost UTF-8 on page %d", page+1)
		}
		v.Act("next", "", "")
	}
}

func TestViewerTableSniffBoundary(t *testing.T) {
	for _, r := range []string{"é", "本", "🌍"} {
		for split := 1; split < len(r); split++ {
			body := strings.Repeat("a", 1024-split) + r + ",1\n"
			if !strings.Contains(Source([]byte(body), "text/csv", "", nil).Output(), body) {
				t.Errorf("lost %s split after byte %d", r, split)
			}
		}
	}
	// A genuine windows-1252 byte before a comma still needs decoding.
	body := strings.Repeat("a", 1023) + "\xe9,1\n"
	if !strings.Contains(Source([]byte(body), "text/csv", "", nil).Output(), "é,1") {
		t.Error("lost windows-1252 at sniff boundary")
	}
}
