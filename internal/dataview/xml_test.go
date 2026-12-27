package dataview

import (
	"strings"
	"testing"
)

func TestXMLTree(t *testing.T) {
	v := open(`<?test ok?><p:r xmlns:p="urn:x" a="1"><!--c--><![CDATA[<img>]]>hello</p:r>`, "application/xml")
	if v.issue != "" || len(v.rows) != 7 || v.path(3) != "/p:r[1]/@a" || !strings.Contains(v.pretty, "<![CDATA[<img>]]>") || strings.Contains(v.HTML(), "<img>") {
		t.Fatal(v.HTML(), v.rows)
	}
	if v := open("<a></b>", "text/xml"); v.issue != "error" || v.offset == 0 {
		t.Fatal(v.issue)
	}
	if v := open(`<!DOCTYPE a SYSTEM "http://example.invalid/evil"><a/>`, "text/xml"); v.mode != "raw" {
		t.Fatal(v.HTML())
	}
}

func TestViewerXMLSource(t *testing.T) {
	for _, c := range []struct {
		body, charset, want string
		fallback            bool
	}{
		{`<?xml version="1.0" encoding="ISO-8859-1"?>` + "<a>caf\xe9</a>", "", "café", false},
		{"<!DOCTYPE a><a>caf\xe9</a>", "windows-1252", "café", true},
		{"<a>caf\xe9</b>", "iso-8859-1", "café", true},
		{"\xff\xfe<\x00a\x00>\x00\xe9\x00<\x00/\x00a\x00>\x00", "windows-1252", "&lt;a&gt;é", false},
		{"\x00<\x00a\x00>\x00x", "utf-16be", "&lt;a&gt;x", true},
	} {
		v := Open([]byte(c.body), "text/xml", c.charset, nil, false, func() bool { return false })
		if (v.mode == "raw") != c.fallback {
			t.Errorf("mode %s", v.mode)
		}
		v.Act("raw", "", "")
		if !strings.Contains(v.Output(), c.want) || string(v.Body) != c.body {
			t.Errorf("bad source %q", v.Output())
		}
	}
}

func TestViewerXMLSourcePages(t *testing.T) {
	// The high surrogate ends page one. The low surrogate starts page two.
	body := []byte("\xff\xfe<\x00r\x00>\x00" + strings.Repeat("x\x00", chunk/2-5) + "\x3d\xd8\x00\xde<\x00/\x00r\x00>\x00")
	for _, v := range []*View{Source(body, "text/xml", "", nil), open(string(body), "text/xml")} {
		v.Act("raw", "", "")
		first := v.Output()
		v.Act("next", "", "")
		second := v.Output()
		v.Act("prev", "", "")
		if v.Output() != first || strings.Contains(first+second, "�") || !strings.Contains(second, "😀") {
			t.Error("split UTF-16 pair")
		}
	}
	v := Source([]byte(`<?xml version="1.0" encoding="ISO-8859-1"?>`+"<a>caf\xe9</a>"), "application/xml", "", nil)
	if !strings.Contains(v.HTML(), "café") {
		t.Error("missing declaration on source fallback")
	}
}
