package engine

import (
	"net/url"
	"strconv"

	"browser/a11y"
	"browser/a11y/axtree"
	"browser/dom"
	"browser/internal/i18n"
)

// Build a small, independent accessibility tree only on request. The
// inspector must not attach an OS accessibility bridge, retain DOM nodes
// or copy input values. This view deliberately stops at frame boundaries.
const (
	inspectAXNodes = 4096
	inspectAXRows  = 160
	inspectAXWalk  = 16384
)

type inspectAXPanel struct {
	Ref            string
	Selected       *inspectAXRow
	Rows           []inspectAXRow
	Order, Limited bool
}

type inspectAXRow struct {
	Ref, Label, Role, Name, NameSource, States, Description string
	Position, Indent                                        int
	Exposed                                                 bool
}

func inspectAccess(d *Doc, ref string, order bool) *inspectAXPanel {
	ds := d.ds
	if ds == nil || ds.unloaded || ds.doc == nil || ds.parent != nil || agentInternal(ds) {
		return nil
	}
	v := &inspectAXPanel{Ref: ref, Order: order}
	t := axtree.New(axtree.Options{MaxNodes: inspectAXNodes, MaxDepth: 128})
	top := &axtree.Doc{Doc: ds.doc, Res: ds.res, Layout: ds.layoutTree(), LayoutGen: 1}
	t.Update(ds.p.a11yEnv(ds, top))
	stops, limited := ds.tabOrderWithin(inspectAXWalk)
	v.Limited = limited || t.Len() >= inspectAXNodes
	positions := make(map[*dom.Node]int, len(stops))
	if !limited {
		for i, stop := range stops {
			positions[stop] = i + 1
		}
	}
	makeRow := func(n *a11y.Node, dn *dom.Node, depth int) inspectAXRow {
		row := inspectAXRow{Indent: min(12, depth)*12 + 6}
		if dn != nil && dn.Type == dom.ElementNode {
			row.Ref = d.AgentRef(dn)
			row.Label = inspectLabel(dn)
			row.Position = positions[dn]
		}
		if n == nil || n.ID == 0 || n.States.Has(a11y.StateInvisible) {
			return row
		}
		row.Exposed = true
		row.Role = agentRoleName(n.Role)
		row.Name = inspectText(n.Name, 256)
		if row.Ref != "" && row.Ref == ref {
			row.NameSource = inspectNameSource(n.NameFrom)
			row.Description = inspectText(n.Description, 512)
			row.States = (n.States &^ a11y.StateVisited).String()
		}
		return row
	}
	if ref != "" {
		if dn, err := d.AgentResolve(ref); err == nil && dn != nil && dn.Type == dom.ElementNode && d.agentDocOf(dn) == ds {
			n, _ := t.Node(t.ID(dn))
			sel := makeRow(&n, dn, 0)
			v.Selected = &sel
		}
	}
	if order {
		for _, dn := range stops[:min(len(stops), inspectAXRows)] {
			n, _ := t.Node(t.ID(dn))
			v.Rows = append(v.Rows, makeRow(&n, dn, 0))
		}
		v.Limited = v.Limited || len(stops) > inspectAXRows
		return v
	}
	t.Walk(func(n *a11y.Node, dn *dom.Node, depth int) bool {
		if len(v.Rows) >= inspectAXRows {
			v.Limited = true
			return false
		}
		if n.States.Has(a11y.StateInvisible) {
			return false
		}
		if n.Role != a11y.RoleLineBreak {
			v.Rows = append(v.Rows, makeRow(n, dn, depth))
		}
		return true
	})
	return v
}

func inspectNameSource(from a11y.NameFrom) string {
	switch from {
	case a11y.NameFromAttribute:
		return i18n.T("inspectax.attribute", "Attribute")
	case a11y.NameFromRelatedElement:
		return i18n.T("inspectax.related", "Related element")
	case a11y.NameFromContents:
		return i18n.T("inspectax.content", "Contents")
	case a11y.NameFromTitle:
		return "title"
	case a11y.NameFromPlaceholder:
		return "placeholder"
	case a11y.NameFromValue:
		return "value"
	case a11y.NameFromProhibited:
		return i18n.T("inspectax.prohibited", "Naming is prohibited for this role")
	}
	return "—"
}

func (v *inspectAXPanel) signature(h *fnvHash) {
	if v == nil {
		return
	}
	h.str(v.Ref)
	h.bool(v.Order, v.Limited, v.Selected != nil)
	add := func(r inspectAXRow) {
		h.str(r.Ref)
		h.str(r.Label)
		h.str(r.Role)
		h.str(r.Name)
		h.int(int64(r.Indent))
		h.int(int64(r.Position))
		h.bool(r.Exposed)
	}
	if r := v.Selected; r != nil {
		add(*r)
		h.str(r.NameSource)
		h.str(r.States)
		h.str(r.Description)
	}
	for _, r := range v.Rows {
		add(r)
	}
}

// Only a displayed node reference can change selection. There are no
// actions on the inspected node, including focus and click.
func (st *inspectDoc) accessAction(q url.Values) {
	v := st.snap.Access
	if v == nil || inspectViewName(q) != "accessibility" || !st.snap.currentDocument() ||
		q.Get("document") != strconv.FormatUint(st.document, 10) || v.Ref != q.Get("el") {
		return
	}
	switch q.Get("cmd") {
	case "tree", "order":
		st.accessOrder = q.Get("cmd") == "order"
	case "element":
		if v.Selected != nil && inspectRefOK(v.Selected.Ref) {
			q.Set("view", "element")
			q.Set("el", v.Selected.Ref)
		}
	default:
		if ref := q.Get("pick"); inspectRefOK(ref) {
			for _, row := range v.Rows {
				if ref == row.Ref {
					q.Set("el", ref)
					return
				}
			}
		}
	}
}

const inspectAccessButton = `<button type="submit" name="view" value="accessibility"{{if eq .View "accessibility"}} class="on" aria-current="page"{{end}}>{{T "inspectax.title" "Accessibility"}}</button>`

const inspectAccessHTML = `
{{if eq .View "accessibility"}}<section id="accessibility">
{{with .Access}}<form class="bar" method="post" action="about:inspect"><input type="hidden" name="op" value="ax"><input type="hidden" name="document" value="{{$.Document}}">
<button type="submit" name="cmd" value="tree"{{if not .Order}} aria-pressed="true"{{end}}>{{T "inspectax.tree" "Accessibility tree"}}</button>
<button type="submit" name="cmd" value="order"{{if .Order}} aria-pressed="true"{{end}}>{{T "inspectax.order" "Tab order"}}</button>
{{if .Selected}}<button type="submit" name="cmd" value="element">{{T "inspectpage.element" "Element"}} · {{.Selected.Label}}</button>{{end}}
<span class="note">{{T "inspectax.scope" "Top document only. Select an element to see how its name was computed."}}</span></form>
{{with .Selected}}<section class="detail">
{{if .Exposed}}<h2>{{.Role}} · {{if .Name}}{{.Name}}{{else}}—{{end}}</h2>
<table class="kv"><tr><td class="k">{{T "inspectax.from" "Name source"}}</td><td class="v">{{.NameSource}}</td></tr>
{{if .Description}}<tr><td class="k">{{T "inspectax.description" "Description"}}</td><td class="v">{{.Description}}</td></tr>{{end}}
{{if .States}}<tr><td class="k">{{T "inspectax.states" "States"}}</td><td class="v">{{.States}}</td></tr>{{end}}
<tr><td class="k">{{T "inspectax.order" "Tab order"}}</td><td class="v">{{if .Position}}{{.Position}}{{else}}—{{end}}</td></tr></table>
{{else}}<p class="note">{{T "inspectax.excluded" "This element has no separate node in the captured accessibility tree."}}</p>{{end}}</section>
{{else}}{{if .Ref}}<p class="note">{{T "inspectax.missing" "The selected element is outside the current document."}}</p>{{end}}{{end}}
{{if .Limited}}<p class="warn">{{T "inspectax.limited" "Partial list. The inspector reached its page or display limit."}}</p>{{end}}
<form method="post" action="about:inspect"><input type="hidden" name="op" value="ax"><input type="hidden" name="document" value="{{$.Document}}">
<table class="ax"><thead><tr><th class="axrole">{{T "inspectax.role" "Role"}}</th><th>{{T "inspectax.name" "Accessible name"}}</th><th class="axel">{{T "inspectpage.element" "Element"}}</th><th class="axorder">{{T "inspectax.order" "Tab order"}}</th></tr></thead><tbody>
{{range .Rows}}<tr{{if and .Ref (eq .Ref $.Access.Ref)}} class="picked" aria-current="true"{{end}}><td style="padding-left:{{.Indent}}px">{{if .Ref}}<button class="link" type="submit" name="pick" value="{{.Ref}}">{{if .Role}}{{.Role}}{{else}}{{.Label}}{{end}}</button>{{else}}{{.Role}}{{end}}</td>
<td>{{if .Name}}{{.Name}}{{else}}—{{end}}</td><td><code>{{.Label}}</code></td><td>{{if .Position}}{{.Position}}{{else}}—{{end}}</td></tr>
{{else}}<tr><td colspan="4">{{T "inspectax.empty" "No matching nodes."}}</td></tr>{{end}}</tbody></table>
</form>
{{else}}{{if not .Busy}}<p class="note">{{T "common.loading" "Loading…"}}</p>{{end}}{{end}}</section>{{end}}
`

const inspectAccessCSS = `
#accessibility .detail h2,#accessibility button,#accessibility td{overflow-wrap:anywhere;white-space:normal}
#accessibility table.kv td.k{width:24%;word-break:normal}
#accessibility .bar button{max-width:100%}
#accessibility .picked,#accessibility [aria-pressed=true]{background:rgba(66,133,244,.18)}
.ax{width:100%;table-layout:fixed;margin-top:8px;font-size:13px;border-collapse:collapse}
.ax .axrole{width:24%}
.ax .axel{width:24%}
.ax .axorder{width:12%}
.ax th{overflow-wrap:anywhere}
.ax td,.ax th{text-align:left;padding:4px 6px;border-bottom:1px solid #8883;vertical-align:top}
.ax button.link{font:inherit;text-align:left;padding:0;max-width:100%}
@media (max-width:760px){
#accessibility .ax td:first-child{padding-left:6px!important}
.ax .axrole{width:28%}
.ax .axorder{width:16%}
}
`
