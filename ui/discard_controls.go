package ui

import (
	"strconv"
	"strings"

	"browser/dom"
	"browser/engine"
	"browser/webapi"
)

type savedControl struct {
	idx                      int
	tag, typ, id, name, form string
	value                    string
	checked                  bool
	selected                 []int
	options                  int
}

type savedMedia struct {
	idx          int
	tag, id, src string
	time         float64
}

// Preflight the whole tree before calling DOM helpers that walk option
// lists or radio groups. A partial scan could miss protected input.
type discardScan struct {
	nodes, options             int
	controls, media, protected []*dom.Node
}

func (s *discardScan) scan(doc *dom.Document, protectOnly bool) bool {
	if doc == nil {
		return false
	}
	roots := []*dom.Node{doc.Root()}
	for i := 0; i < len(roots); i++ {
		root := roots[i]
		depth := 0
		for n := root.FirstChild; n != nil; {
			s.nodes++
			if s.nodes > maxStateNodes || depth > 256 {
				return false
			}
			if r := n.ShadowRoot(); r != nil {
				if len(roots) >= 256 {
					return false
				}
				roots = append(roots, r)
			}
			if n.IsElement() && n.IsHTML() {
				if v, ok := n.GetAttribute("contenteditable"); ok && !strings.EqualFold(v, "false") {
					return false
				}
				switch n.LocalName {
				case "option":
					s.options++
					if s.options > 4096 {
						return false
					}
				case "input", "textarea", "select":
					if len(s.protected) >= 1024 || len(n.GetAttr("type")) > 64 ||
						len(n.GetAttr("form")) > 256 || len(n.GetAttr("size")) > 32 {
						return false
					}
					if n.IsHTMLElement("input") && n.InputType() == "file" && len(webapi.InputFiles(n)) != 0 {
						return false
					}
					if protectOnly || i > 0 {
						if n.ValueDirty() || n.IsHTMLElement("input") && n.Checked() != n.DefaultChecked() {
							return false
						}
						if n.IsHTMLElement("select") {
							s.protected = append(s.protected, n)
						}
					} else {
						if len(s.controls) >= 1024 {
							return false
						}
						s.controls = append(s.controls, n)
					}
				case "audio", "video":
					if !protectOnly && i == 0 && len(s.media) < 16 {
						s.media = append(s.media, n)
					}
				}
			}
			if n.FirstChild != nil {
				depth++
				n = n.FirstChild
				continue
			}
			for n != root && n.NextSibling == nil {
				depth--
				n = n.Parent
			}
			if n == root {
				break
			}
			n = n.NextSibling
		}
	}
	return true
}

// Single selects without a selected attribute normally start on the
// first enabled option. That implicit default is not an edit.
func discardSelection(n *dom.Node, opts []*dom.Node) ([]int, bool) {
	var selected []int
	changed := false
	last, first := -1, -1
	for i, o := range opts {
		selectedNow := o.Selected()
		if selectedNow {
			selected = append(selected, i)
		}
		if selectedNow != o.DefaultSelected() {
			changed = true
		}
		if o.DefaultSelected() {
			last = i
		}
		if first < 0 && !o.IsDisabled() {
			first = i
		}
	}
	if !n.IsMultipleSelect() {
		size, _ := strconv.Atoi(dom.TrimASCIIWhitespace(n.GetAttr("size")))
		if last < 0 && size <= 1 {
			last = first
		}
		changed = len(selected) != 0 || last != -1
		if len(selected) == 1 && selected[0] == last {
			changed = false
		}
	}
	return selected, changed
}

func discardAllowed(n *dom.Node) bool {
	a := n.GetAttr("autocomplete")
	if len(a) > 256 {
		return false
	}
	for _, token := range strings.Fields(strings.ToLower(a)) {
		switch token {
		case "off", "new-password", "current-password", "one-time-code":
			return false
		}
		if strings.HasPrefix(token, "cc-") {
			return false
		}
	}
	return true
}

func controlKey(n *dom.Node, idx int) (savedControl, bool) {
	c := savedControl{idx: idx, tag: strings.Clone(n.LocalName), id: n.GetAttr("id"), name: n.GetAttr("name")}
	if n.IsHTMLElement("input") {
		c.typ = strings.Clone(n.InputType())
	}
	if len(c.id) > 256 || len(c.name) > 256 || !discardAllowed(n) || n.State&dom.StateAutofill != 0 {
		return savedControl{}, false
	}
	if f := n.FormOwner(); f != nil {
		if !discardAllowed(f) || len(f.GetAttr("id")) > 256 || len(f.GetAttr("action")) > 512 {
			return savedControl{}, false
		}
		c.form = f.GetAttr("id") + "\x00" + f.GetAttr("action")
	}
	return c, true
}

func captureDocState(d *engine.Doc, private bool) (discardState, bool) {
	var scan discardScan
	native := d.CaptureDiscard(private, func(doc *dom.Document) bool { return scan.scan(doc, true) })
	if native == nil || !scan.scan(d.Document(), false) {
		return discardState{}, false
	}
	for _, n := range scan.protected {
		if _, changed := discardSelection(n, n.Options()); changed {
			return discardState{}, false
		}
	}
	st := discardState{native: native, url: d.URL()}
	st.scrollX, st.scrollY = d.Scroll()
	if !st.captureControls(scan.controls, native.ScrollOnly) {
		return discardState{}, false
	}
	if !native.ScrollOnly {
		for i, n := range scan.media {
			src, pos := d.DiscardMedia(n)
			id := n.GetAttr("id")
			if src != "" && pos > 0 && len(id) <= 256 {
				st.media = append(st.media, savedMedia{i, strings.Clone(n.LocalName), strings.Clone(id), strings.Clone(src), pos})
			}
		}
	}
	return st, true
}

func canResumeText(n *dom.Node, c savedControl) bool {
	if c.name == "" || (c.tag != "textarea" && c.typ != "text" && c.typ != "search") {
		return false
	}
	a := n.GetAttr("autocomplete")
	if f := n.FormOwner(); a == "" && f != nil {
		a = f.GetAttr("autocomplete")
	}
	return strings.EqualFold(strings.TrimSpace(a), "on")
}

func (st *discardState) captureControls(controls []*dom.Node, private bool) bool {
	left := 64 << 10
	for i, n := range controls {
		c, allowed := controlKey(n, i)
		switch {
		case n.IsHTMLElement("select"):
			opts := n.Options()
			c.options = len(opts)
			var changed bool
			c.selected, changed = discardSelection(n, opts)
			if !changed {
				continue
			}
		case n.IsHTMLElement("input") && (n.InputType() == "checkbox" || n.InputType() == "radio"):
			if n.Checked() == n.DefaultChecked() {
				continue
			}
			c.checked = n.Checked()
		default:
			if !n.ValueDirty() {
				continue
			}
			if n.IsHTMLElement("input") && n.InputType() == "password" {
				return false
			}
			if n.IsHTMLElement("input") && n.BadInput() {
				return false // an incomplete edit ("-" in a number field) has no value to save
			}
			if private || !allowed {
				return false
			}
			v := n.Value()
			// Keep drafts live unless the field has a stable name and
			// explicitly permits completion. Never infer consent from a
			// missing attribute, or copy hidden inputs and submit values.
			if v != "" && c.typ != "range" && c.typ != "color" {
				if !canResumeText(n, c) {
					return false
				}
			}
			if len(v) > 4096 {
				return false
			}
			c.value = strings.Clone(v)
		}
		left -= len(c.name) + len(c.id) + len(c.form) + len(c.value) + 8*len(c.selected)
		if private || !allowed || left < 0 || len(st.controls) >= maxSavedControls {
			return false
		}
		c.id, c.name = strings.Clone(c.id), strings.Clone(c.name)
		st.controls = append(st.controls, c)
	}
	return true
}

func applyDocState(d *engine.Doc, st *discardState) {
	if len(st.controls) == 0 && len(st.media) == 0 {
		return
	}
	var scan discardScan
	if !scan.scan(d.Document(), false) {
		return
	}
	st.applyControls(scan.controls)
	for _, m := range st.media {
		if m.idx >= len(scan.media) {
			break
		}
		n := scan.media[m.idx]
		if n.LocalName == m.tag && n.GetAttr("id") == m.id {
			d.RestoreDiscardMedia(n, m.src, m.time)
		}
	}
}

func (st *discardState) applyControls(controls []*dom.Node) {
	for _, c := range st.controls {
		if c.idx >= len(controls) {
			break
		}
		n := controls[c.idx]
		key, ok := controlKey(n, c.idx)
		if !ok || key.tag != c.tag || key.typ != c.typ || key.id != c.id || key.name != c.name || key.form != c.form || c.value != "" && c.typ != "range" && c.typ != "color" && !canResumeText(n, key) {
			continue
		}
		switch {
		case c.tag == "select":
			opts := n.Options()
			if len(opts) != c.options {
				continue
			}
			if _, changed := discardSelection(n, opts); changed {
				continue
			}
			k := 0
			for i, o := range opts {
				want := k < len(c.selected) && c.selected[k] == i
				if want {
					k++
				}
				o.SetSelected(want)
			}
		case c.typ == "checkbox" || c.typ == "radio":
			if n.Checked() == n.DefaultChecked() {
				n.SetChecked(c.checked)
			}
		default:
			if !n.ValueDirty() {
				n.SetValue(c.value)
			}
		}
	}
}
