package engine

import (
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"browser/dom"
	"browser/internal/i18n"
)

// Labels are short, single-line character data. Never present an editable
// copy that has been truncated, sanitized or normalized for a form field.
const inspectLabelBytes = 1024

func inspectLabelValid(value string) bool {
	return len(value) <= inspectLabelBytes && agentClean(value, 0) == value && !strings.ContainsAny(value, "\u2028\u2029")
}

// Element and text refs are scoped to one top-level page. The inspector
// receives no live DOM pointer, even for Undo.
type inspectLabelSnapshot struct {
	ref, node, text string
}

func (s inspectLabelSnapshot) signature(h *fnvHash) {
	h.str(s.ref)
	h.str(s.node)
	h.str(s.text)
}

// Require a direct, ordinary light-DOM path to the top-level HTML body.
// A span inside an option, contenteditable section, template, shadow host,
// foreignObject or custom element is not an ordinary label.
func inspectLabelPath(doc *dom.Document, n *dom.Node) bool {
	for x, depth := n, 0; x != nil && depth < 128; x, depth = x.Parent, depth+1 {
		if !x.IsHTML() || x.Prefix != "" || x.OwnerDocument != doc || x.IsShadowHost() || x.HasAttribute("contenteditable") ||
			x.HasAttribute("is") || x.IsValue() != "" || x.IsCustom() {
			return false
		}
		switch x.LocalName {
		case "a", "button", "label", "h1", "h2", "h3", "h4", "h5", "h6", "p", "span", "div", "strong", "em", "li", "dt", "dd", "small", "b", "i":
		case "body":
			if depth == 0 || x != doc.Body() {
				return false
			}
		case "html":
			return depth > 1 && x == doc.DocumentElement() && x.Parent == &doc.Node
		case "main", "section", "nav", "article", "aside", "header", "footer", "address", "form", "fieldset", "legend", "ul", "ol", "dl", "figure", "figcaption", "blockquote", "details", "summary", "dialog", "table", "tbody", "thead", "tfoot", "tr", "td", "th":
			if depth == 0 {
				return false
			}
		default:
			return false
		}
		if x.Parent.IsHTMLElement("html") && !x.IsHTMLElement("body") {
			return false
		}
	}
	return false
}

func inspectLabelText(d *Doc, n *dom.Node) inspectLabelSnapshot {
	ds := d.ds
	if ds == nil || ds.parent != nil || !ds.parseDone || ds.parsing || ds.unloading || ds.unloaded || agentInternal(ds) ||
		ds.doc == nil || !ds.doc.IsHTML || n == nil || n.OwnerDocument != ds.doc {
		return inspectLabelSnapshot{}
	}
	t := n.FirstChild
	if t == nil || t != n.LastChild || t.Type != dom.TextNode || t.OwnerDocument != ds.doc || t.Parent != n ||
		!inspectLabelValid(t.Data) || !inspectLabelPath(ds.doc, n) {
		return inspectLabelSnapshot{}
	}
	return inspectLabelSnapshot{ref: d.AgentRef(n), node: d.AgentRef(t), text: strings.Clone(t.Data)}
}

type inspectLabelEditor struct {
	ref         string
	revision    uint64
	bound, undo inspectLabelSnapshot
	before      string
	pending     *atomic.Bool
}

func (s *inspectLabelEditor) signature(h *fnvHash) { h.int(int64(s.revision)) }

func (s *inspectLabelEditor) selectRef(ref string) {
	if s.ref == ref {
		return
	}
	// A target task that has already claimed the edit must still deliver
	// its receipt so Undo works after a trip to Accessibility and back.
	if s.pending != nil && s.pending.CompareAndSwap(false, true) {
		s.pending = nil
	}
	s.ref = ref
	s.bound = inspectLabelSnapshot{}
	s.revision++
}

type inspectLabelView struct {
	Revision   uint64
	Text       string
	Undo, Busy bool
}

func (s *inspectLabelEditor) view(e *inspectElem) *inspectLabelView {
	s.selectRef(e.Ref)
	label := e.LabelText
	if s.bound != label {
		s.bound = label
		s.revision++
	}
	if label.ref == "" {
		return nil
	}
	return &inspectLabelView{Revision: s.revision, Text: label.text, Undo: s.undo == label, Busy: s.pending != nil}
}

func inspectLabelStale() string {
	return i18n.T("inspectlabel.stale", "The label changed or is no longer available.")
}

func (p *Page) inspectEditLabel(st *inspectDoc, tgt InspectTarget, q, view url.Values) string {
	value, single := q.Get("labelValue"), len(q["labelValue"]) == 1
	q.Del("labelValue")
	s, e := &st.labelEdit, st.snap.El
	if s.pending != nil || e == nil || !st.snap.currentDocument() || e.page != tgt.Page() ||
		inspectViewName(view) != "element" || inspectViewName(q) != "element" || e.Ref != s.ref ||
		e.Ref != view.Get("el") || e.Ref != q.Get("el") || e.Ref != q.Get("ref") ||
		q.Get("document") != strconv.FormatUint(st.document, 10) || q.Get("revision") != strconv.FormatUint(s.revision, 10) {
		return ""
	}
	target := e.LabelText
	if target.ref == "" || target.ref != e.Ref || target.node == "" || target != s.bound {
		return ""
	}
	cmd := q.Get("cmd")
	switch cmd {
	case "apply":
		if !single {
			return ""
		}
	case "undo":
		if target != s.undo {
			return ""
		}
		value = s.before
	default:
		return ""
	}
	if !inspectLabelValid(value) {
		return i18n.T("inspectlabel.invalid", "Enter a single line of plain text up to 1024 bytes without control characters.")
	}
	if value == target.text {
		return ""
	}

	// Snapshot refs and text travel to the target together. Only its loop
	// can recheck the document, path, text node identity and prior value.
	ds, tp, gen, doc := p.cur, e.page, st.snap.gen, st.document
	visits := st.snap.inspectEpoch
	until := time.Now().Add(inspectSnapTimeout)
	ticket := new(atomic.Bool)
	s.pending = ticket
	if !tp.post("internal-page", func() {
		ok := false
		defer ds.post("internal-page", func() {
			if !ds.channelOK() || ds.ipage.insp != st || st.document != doc || s.pending != ticket {
				return
			}
			s.pending = nil
			s.revision++
			if cmd == "undo" {
				s.undo, s.before = inspectLabelSnapshot{}, ""
			} else if ok {
				s.undo, s.before = target, target.text
				s.undo.text = value
			}
			if !ok {
				ds.inspectToast(inspectLabelStale())
			}
			ds.inspectSnapshot(true)
		})
		if tp.cur == nil || tp.cur.gen != gen || tp.inspectEpoch.Load() != visits || tgt.Page() != tp ||
			p.running.Load() != ds || p.closing.Load() || tp.closing.Load() || time.Now().After(until) {
			return
		}
		d := &Doc{ds: tp.cur}
		n, err := d.AgentResolve(target.ref)
		if err != nil || inspectLabelText(d, n) != target || !ticket.CompareAndSwap(false, true) {
			return
		}
		// CharacterData preserves the node, observer notifications and
		// layout invalidation. The string is never parsed as HTML.
		t := n.FirstChild
		t.SetData(value)
		ok = t == n.FirstChild && t == n.LastChild && t.Data == value
	}) {
		s.pending = nil
		return inspectLabelStale()
	}
	return ""
}

// Keep an unsubmitted draft through unrelated live refreshes. The id
// changes when the document, selection, text node or its contents change.
const inspectLabelHTML = `{{with $.EditLabel}}
<form class="bar" method="post" action="about:inspect">
<input type="hidden" name="op" value="labeltext"><input type="hidden" name="document" value="{{$.Document}}">
<input type="hidden" name="ref" value="{{$.El}}"><input type="hidden" name="revision" value="{{.Revision}}">
<label for="label-{{$.Document}}-{{.Revision}}">{{T "inspectlabel.text" "Label text"}}</label>
<input id="label-{{$.Document}}-{{.Revision}}" type="text" name="labelValue" maxlength="1024" value="{{.Text}}" data-filter autocomplete="off" spellcheck="false"
 style="flex:1 1 11em;min-width:0;max-width:100%;box-sizing:border-box"{{if .Busy}} disabled{{end}}>
<button type="submit" name="cmd" value="apply"{{if .Busy}} disabled{{end}}>{{T "inspectlabel.apply" "Apply"}}</button>
{{if .Undo}}<button type="submit" name="cmd" value="undo"{{if .Busy}} disabled{{end}}>{{T "inspectlabel.undo" "Undo label edit"}}</button>{{end}}
</form>{{end}}`
