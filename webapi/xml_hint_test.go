package webapi

import (
	"strings"
	"testing"

	"browser/dom"
)

func TestXMLSizeHintAllocations(t *testing.T) {
	doc := dom.NewXMLDocument()
	root := doc.CreateDocumentFragment()
	const chunk = "0123456789abcdef"
	for i := 0; i < 4096; i++ {
		root.AppendChild(doc.CreateTextNode(chunk))
	}
	want := strings.Repeat(chunk, 4096)
	for name, serialize := range map[string]func() string{
		"outer":    func() string { return XMLString(root) },
		"children": func() string { var b strings.Builder; serializeXMLChildren(&b, root); return b.String() },
	} {
		var got string
		allocs := testing.AllocsPerRun(10, func() { got = serialize() })
		if got != want {
			t.Fatal("unexpected XML output")
		}
		t.Logf("%s %.1f allocations", name, allocs)
		if allocs > 15 {
			t.Errorf("%s took %.1f allocations, want <=15", name, allocs)
		}
	}
}

func TestXMLSizeHintDepth(t *testing.T) {
	doc := dom.NewXMLDocument()
	root := doc.NewElement("", "x")
	n := root
	for i := 0; i < maxXMLSerializeDepth; i++ {
		child := doc.NewElement("", "x")
		if err := n.AppendChild(child); err != nil {
			t.Fatal(err)
		}
		n = child
	}
	before := xmlSizeHint(root, true)
	if err := n.AppendChild(doc.CreateTextNode(strings.Repeat("x", 1<<20))); err != nil {
		t.Fatal(err)
	}
	if xmlSizeHint(root, true) != before || xmlSizeHint(root, false) < 1<<20 {
		t.Error("wrong cutoff for outer or inner XML")
	}
}
