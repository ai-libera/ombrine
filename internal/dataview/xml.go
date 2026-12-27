package dataview

import (
	"html"
	"strconv"
	"strings"

	"browser/dom"
	"browser/netload"
	"browser/xml"
)

// The XML parser resolves BOM, transport and declaration precedence even
// on syntax errors. Only its first 1024 bytes can affect encoding detection.
func (v *View) xmlSource(charset string) {
	doc, _ := xml.ParseBytes(v.Body[:min(1024, len(v.Body))], xml.Options{Charset: charset, Limits: xml.Limits{MaxDepth: 1, MaxNodes: 1, MaxEntityBytes: 1, MaxEntityExpansions: 1}})
	v.sourceEncoding(doc.CharacterSet)
}

func (v *View) sourceEncoding(name string) {
	if d := netload.NewDecoder(name); d != nil {
		v.decoders = []netload.Decoder{*d}
	}
}

func (v *View) xml(charset string) {
	lim := xml.Limits{MaxDepth: maxDepth, MaxAttrs: 128, MaxAttrValueLen: maxField, MaxCommentLen: maxField, MaxNodes: 12000, MaxInputSize: maxBytes, MaxEntityExpansions: 1, MaxEntityBytes: 1, MaxEntityDepth: 1}
	doc, err := xml.ParseBytes(v.Body, xml.Options{Charset: charset, Limits: lim, Abort: v.stop})
	v.sourceEncoding(doc.CharacterSet)
	if err != nil {
		if e, ok := err.(*xml.SyntaxError); ok && !strings.Contains(e.Msg, "limit") {
			v.fail(e.Offset)
		} else {
			v.issue = "limit"
		}
		return
	}
	var b strings.Builder
	// Resolve slices after the builder finishes growing so intermediate
	// buffers aren't kept alive by earlier elements.
	type span struct{ row, start, end int }
	var elements []span
	var walk func(*dom.Node, int, int)
	walk = func(first *dom.Node, parent, depth int) {
		counts := map[string]int{}
		for n := first; n != nil; n = n.NextSibling {
			if v.issue != "" {
				return
			}
			if len(v.rows)+1+len(n.Attrs) > maxNodes || len(n.Data) > maxField || v.stop() {
				v.issue = "limit"
				return
			}
			i := len(v.rows)
			name := n.NodeName()
			r := row{parent: parent, depth: depth, open: depth < 2, value: n.Data}
			switch n.Type {
			case dom.ElementNode:
				name = n.QualifiedName()
				r.label = "<" + name + ">"
				r.value = name
			case dom.TextNode:
				r.label = strconv.Quote(n.Data)
			case dom.CommentNode:
				r.label = "<!--" + n.Data + "-->"
			case dom.CDATASectionNode:
				r.label = "<![CDATA[" + n.Data + "]]>"
			case dom.ProcessingInstructionNode:
				r.label = "<?" + n.Target + " " + n.Data + "?>"
			default:
				v.issue = "limit"
				return
			}
			counts[name]++
			r.path = "/" + name + "[" + strconv.Itoa(counts[name]) + "]"
			v.rows = append(v.rows, r)
			indent := strings.Repeat("  ", depth)
			b.WriteString(indent)
			if n.Type != dom.ElementNode {
				if n.Type == dom.TextNode {
					b.WriteString(html.EscapeString(n.Data))
				} else {
					b.WriteString(r.label)
				}
				b.WriteByte('\n')
				continue
			}
			start := b.Len()
			b.WriteString("<" + name)
			for _, a := range n.Attrs {
				key := a.QualifiedName()
				v.rows = append(v.rows, row{parent: i, depth: depth + 1, path: "/@" + key, label: "@" + key + " = " + strconv.Quote(a.Value), value: a.Value})
				b.WriteString(" " + key + "=\"" + html.EscapeString(a.Value) + "\"")
			}
			b.WriteString(">\n")
			walk(n.FirstChild, i, depth+1)
			b.WriteString(indent + "</" + name + ">")
			elements = append(elements, span{i, start, b.Len()})
			b.WriteByte('\n')
		}
	}
	walk(doc.FirstChild, -1, 0)
	v.pretty = b.String()
	for _, e := range elements {
		v.rows[e.row].value = v.pretty[e.start:e.end]
	}
}
