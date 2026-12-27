package engine

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"browser/css"
	"browser/dom"
	"browser/style"
)

type inspectRuleView struct {
	Inline               []inspectInlineRow
	Matched              []inspectMatchedRule
	Layout, Tracks       string
	Limited              bool
	Editing              *inspectRuleTarget
	Draft, Undo, Problem string
	Busy                 bool
	Revision             uint64
}

type inspectInlineRow struct {
	Index              int
	Text               string
	Disabled, Editable bool
}

type inspectMatchedRule struct {
	Selector, Specificity, Ancestor string
	Declarations                    []string
	Edit                            *inspectRuleTarget
}

func (v inspectRuleView) signature(h *fnvHash) {
	h.str(v.Layout)
	h.str(v.Tracks)
	h.bool(v.Limited)
	for _, r := range v.Matched {
		h.str(r.Selector)
		h.str(r.Specificity)
		h.str(r.Ancestor)
		h.bool(r.Edit != nil)
		if r.Edit != nil {
			h.str(r.Edit.Selector)
		}
		for _, decl := range r.Declarations {
			h.str(decl)
		}
	}
}

func inspectRules(d *Doc, n *dom.Node, e *inspectElem) (v inspectRuleView) {
	ds, err := d.agentElementDoc(n)
	if err != nil || ds.res == nil {
		return v
	}
	if !e.ReadOnly && e.Inline != "" {
		for i, part := range css.DeclarationSegments(e.Inline) {
			row, ok := inspectInlinePart(part)
			if !ok {
				continue
			}
			if len(v.Inline) >= 64 {
				v.Limited = true
				break
			}
			row.Index = i
			row.Editable = row.Editable && (row.Disabled || len(e.Inline)+len(inspectOff)+2 <= inspectInlineMax)
			v.Inline = append(v.Inline, row)
		}
	}
	if cs := ds.res.Style(n); cs != nil && e.Rendered {
		switch {
		case cs.Display.IsFlexContainer():
			v.Layout = "flex"
		case cs.Display.IsGridContainer():
			v.Layout = "grid"
			if cols, rows, ok := ds.tree.GridTracks(n); ok {
				v.Tracks = inspectTrackSizes(cols) + " × " + inspectTrackSizes(rows)
			}
		}
	}
	// Include only inheritable properties from ancestors. They are potential
	// inputs to inheritance; computed style below shows the resulting value.
	budget := 192
	for x, depth := n, 0; x != nil; x, depth = x.StyleParent(), depth+1 {
		if depth >= 8 || budget <= 0 {
			v.Limited = true
			break
		}
		ancestor := ""
		if x != n {
			ancestor = inspectLabel(x)
			if inline := x.GetAttr("style"); inline != "" && len(inline) <= inspectInlineMax {
				if ds.res.StyleAttrBlocked == nil || !ds.res.StyleAttrBlocked(x, inline) {
					v.addRule(inspectMatchedRule{Selector: "style", Ancestor: ancestor}, css.ParseDeclarations(inline), &budget)
				}
			}
		}
		rules, more := ds.res.Engine.InspectRules(style.Element(x), 32)
		v.Limited = v.Limited || more
		var edits map[*css.StyleRule]*inspectRuleTarget
		if x == n && ds == d.ds && n.ContainingShadowRoot() == nil {
			edits = inspectEditTargets(d, e.Ref, rules)
		}
		for _, rule := range rules {
			a, b, c := rule.Specificity.Parts()
			v.addRule(inspectMatchedRule{Selector: agentClean(rule.Selector, 512), Specificity: fmt.Sprintf("(%d, %d, %d)", a, b, c),
				Ancestor: ancestor, Edit: edits[rule.Source]}, rule.Declarations, &budget)
			if budget <= 0 {
				break
			}
		}
	}
	return v
}

func (v *inspectRuleView) addRule(r inspectMatchedRule, decls []css.Declaration, budget *int) {
	for i := range decls {
		if *budget <= 0 {
			v.Limited = true
			break
		}
		*budget--
		decl := &decls[i]
		if r.Ancestor != "" && !inspectInherited(decl.Name) {
			continue
		}
		r.Declarations = append(r.Declarations, inspectText(decl.String(), 1024))
	}
	if len(r.Declarations) > 0 {
		v.Matched = append(v.Matched, r)
	}
}

func inspectInherited(name string) bool {
	if css.IsInherited(name) {
		return true
	}
	for _, long := range css.Longhands(name) {
		if css.IsInherited(long) {
			return true
		}
	}
	return false
}

func inspectTrackSizes(sizes []float64) string {
	var list []string
	for i, size := range sizes {
		if i == 12 {
			list = append(list, "…")
			break
		}
		list = append(list, agentPx(size))
	}
	return strings.Join(list, " ")
}

// Keep disabled declarations visible in the editable style attribute.
// The declaration, whitespace and separator round-trip byte for byte.
const inspectOff = "/* devtools: "

func inspectInlinePart(part string) (row inspectInlineRow, ok bool) {
	if strings.TrimSpace(part) == "" {
		return row, false
	}
	text := part
	if strings.HasPrefix(text, inspectOff) && strings.HasSuffix(text, "*/") {
		text = strings.TrimSuffix(strings.TrimPrefix(text, inspectOff), "*/")
		// Only enable a single visible declaration. A forged comment must
		// never turn into multiple declarations or change the following text.
		parts := css.DeclarationSegments(text + ";")
		if strings.Contains(text, "*/") || len(parts) != 2 || parts[0] != text {
			return row, false
		}
		row.Disabled = true
	}
	if len(css.ParseDeclarations(text)) != 1 {
		return row, false
	}
	row.Text = text
	row.Editable = !strings.Contains(text, "*/")
	return row, true
}

func (p *Page) inspectToggleCSS(st *inspectDoc, tgt InspectTarget, q url.Values) string {
	if st == nil || tgt == nil || inspectViewName(q) != "element" || st.draft != nil {
		return ""
	}
	e := st.snap.El
	if e == nil || e.ReadOnly || e.page == nil || tgt.Page() != e.page || e.Ref != q.Get("ref") || e.Ref != q.Get("el") {
		return ""
	}
	index, err := strconv.Atoi(lastValue(q["decl"]))
	if err != nil {
		return ""
	}
	for _, r := range e.Rules.Inline {
		if !r.Editable || r.Index != index {
			continue
		}
		parts := css.DeclarationSegments(e.Inline)
		if index < 0 || index >= len(parts) {
			return ""
		}
		parts[index] = r.Text
		if !r.Disabled {
			parts[index] = inspectOff + r.Text + "*/"
		}
		src := strings.Join(parts, ";")
		if len(src) <= inspectInlineMax && inspectText(src, inspectInlineMax) == src {
			p.inspectApplyInline(st, e, src, true)
		}
		break
	}
	return ""
}

const inspectRulesHTML = `
{{if .Rules.Inline}}<form action="about:inspect" method="post"><input type="hidden" name="op" value="togglecss"><input type="hidden" name="document" value="{{$.Document}}"><input type="hidden" name="ref" value="{{.Ref}}">
<table class="kv">{{range .Rules.Inline}}<tr><td class="k"><button class="link" type="submit" name="decl" value="{{.Index}}"{{if not .Editable}} disabled{{end}}>{{if .Disabled}}{{T "inspectpage.css_enable" "Enable"}}{{else}}{{T "inspectpage.css_disable" "Disable"}}{{end}}</button></td><td class="v">{{if .Disabled}}<s>{{.Text}}</s>{{else}}{{.Text}}{{end}}</td></tr>{{end}}</table></form>{{end}}
{{with .Rules.Layout}}<p><button type="button" name="el" value="{{$.Elem.Ref}}" data-layout>{{.}} · {{T "inspectpage.css_layout" "Hover to highlight items and spacing"}}</button> <code>{{$.Elem.Rules.Tracks}}</code></p>{{end}}
{{if or .Rules.Matched .Rules.Editing .Rules.Undo .Rules.Problem}}<h2>{{T "inspectpage.css_matched" "Matched CSS rules"}}</h2>
{{with .Rules.Problem}}<p class="note">{{.}}</p>{{end}}
{{if .Rules.Editing}}<form class="inline" action="about:inspect" method="post">
<input type="hidden" name="op" value="rulecss"><input type="hidden" name="document" value="{{$.Document}}"><input type="hidden" name="ref" value="{{.Ref}}"><input type="hidden" name="revision" value="{{.Rules.Revision}}">
<label for="rule-body">{{T "inspectedit.edit" "Edit rule"}} <code>{{.Rules.Editing.Selector}}</code></label>
<textarea id="rule-body" name="body" rows="4" maxlength="16384" autocomplete="off" spellcheck="false" autofocus{{if .Rules.Busy}} readonly{{end}}>
{{.Rules.Draft}}</textarea>
<button type="submit" name="cmd" value="apply" data-guard{{if .Rules.Busy}} disabled{{end}}>{{T "inspectedit.apply" "Apply rule"}}</button>
<button type="submit" name="cmd" value="cancel"{{if .Rules.Busy}} disabled{{end}}>{{T "common.cancel" "Cancel"}}</button></form>
{{else if .Rules.Undo}}<form action="about:inspect" method="post">
<input type="hidden" name="op" value="rulecss"><input type="hidden" name="document" value="{{$.Document}}"><input type="hidden" name="ref" value="{{.Ref}}"><input type="hidden" name="revision" value="{{.Rules.Revision}}">
<button type="submit" name="cmd" value="undo" data-guard{{if .Rules.Busy}} disabled{{end}}>{{T "inspectedit.undo" "Undo rule edit"}}</button> <code>{{.Rules.Undo}}</code></form>{{end}}
{{range $idx, $rule := .Rules.Matched}}<section class="detail">{{if .Ancestor}}<span class="small">{{T "inspectpage.css_ancestor" "Inheritable properties on"}} <code>{{.Ancestor}}</code></span><br>{{end}}
<strong><code>{{.Selector}}</code></strong>{{if .Specificity}} <span class="small">{{T "inspectpage.css_specificity" "Specificity"}} {{.Specificity}}</span>{{end}}
{{if and .Edit (not $.Elem.Rules.Editing)}}<form class="inl" action="about:inspect" method="post">
<input type="hidden" name="op" value="rulecss"><input type="hidden" name="document" value="{{$.Document}}"><input type="hidden" name="ref" value="{{$.Elem.Ref}}"><input type="hidden" name="revision" value="{{$.Elem.Rules.Revision}}"><input type="hidden" name="rule" value="{{$idx}}">
<button type="submit" class="link" name="cmd" value="edit"{{if $.Elem.Rules.Busy}} disabled{{end}}>{{T "inspectedit.edit" "Edit rule"}}</button></form>{{end}}
<table class="kv">{{range .Declarations}}<tr><td class="v">{{.}}</td></tr>{{end}}</table></section>{{end}}{{end}}
{{if .Rules.Limited}}<p class="note">{{T "inspectpage.css_limited" "Some CSS rules or ancestors are omitted."}}</p>{{end}}
`
