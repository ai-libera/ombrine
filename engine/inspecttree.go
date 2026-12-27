package engine

import (
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"browser/dom"
	"browser/internal/geom"
	"browser/layout"
)

const inspectTreeRows = 48

type inspectTreeVersion struct{ layout, display int }

// A row number points into one version of the layout and display list.
// The element ref can still be resolved if that version has changed.
type inspectTreeLink struct {
	version inspectTreeVersion
	ref     string
}

type inspectTreeView struct {
	version                                 inspectTreeVersion
	Frozen                                  bool
	Paint, Limited, Pending, Stale, Missing bool
	Start, End, Prev, Next, Total, Layers   int
	Rows                                    []inspectTreeRow
	Selected                                *inspectTreeRow
	Damage                                  inspectDamageView
}

type inspectTreeRow struct {
	ID, Parent, Other, Indent, Layer   int
	Kind, Detail, Ref, Label, Size, At string
	Anonymous, Current                 bool
	Clips                              []string
	model                              *layout.InspectBoxModel
}

func (r inspectTreeRow) BoxModel() *inspectBoxView {
	m := r.model
	if m == nil {
		return nil
	}
	side := func(a [4]float64) inspectBoxSide {
		return inspectBoxSide{inspectNum(a[0]), inspectNum(a[1]), inspectNum(a[2]), inspectNum(a[3])}
	}
	return &inspectBoxView{M: side(m.Margin), Bo: side(m.Border), P: side(m.Padding),
		W: inspectNum(m.Width), H: inspectNum(m.Height)}
}

func (v *inspectTreeView) signature(h *fnvHash) {
	h.bool(v.Paint, v.Limited, v.Pending, v.Stale, v.Missing, v.Frozen)
	h.int(int64(v.Total))
	h.int(int64(v.Layers))
	h.int(int64(v.Damage.Seq))
	h.int(int64(v.Damage.Selected))
	for _, n := range v.Damage.Frames {
		h.int(int64(n))
	}
	for _, r := range v.Rows {
		h.int(int64(r.ID))
		h.int(int64(r.Parent))
		h.int(int64(r.Other))
		h.int(int64(r.Indent))
		h.int(int64(r.Layer))
		h.str(r.Kind)
		h.str(r.Detail)
		h.str(r.Ref)
		h.str(r.Label)
		h.str(r.Size)
		h.str(r.At)
		h.bool(r.Anonymous, r.Current)
		if r.Current && r.model != nil {
			h.str(fmt.Sprint(*r.model))
		}
		for _, c := range r.Clips {
			h.str(c)
		}
	}
}

// A stale layout may refer to a removed or adopted element. Do not assign
// refs into detached trees, shadow trees or frame documents. Bound the
// parent walk independently of the layout walk.
func inspectTreeElement(ds *docState, n *dom.Node) bool {
	if n == nil || n.Type != dom.ElementNode || n.OwnerDocument != ds.doc {
		return false
	}
	for i := 0; n != nil && i < 512; i++ {
		if n == &ds.doc.Node {
			return true
		}
		n = n.Parent
	}
	return false
}

func inspectTree(d *Doc, paint bool, query inspectEngineQuery) *inspectTreeView {
	if query.held != nil && query.held.Paint == paint {
		return query.held
	}
	ds := d.ds
	v := &inspectTreeView{Paint: paint}
	if paint {
		v.Damage = ds.inspectPaint.damage(0)
	}
	if ds.tree == nil || ds.layoutBusy {
		v.Pending = true
		return v
	}
	v.Stale = !ds.layoutCurrent()
	v.version = inspectTreeVersion{ds.layouts, ds.tree.DisplayGen()}
	if query.link != nil && query.link.version != v.version {
		query.row, query.ref = 0, query.link.ref
		v.Missing = query.ref == ""
	}
	var n *dom.Node
	if query.ref != "" {
		if e, err := d.AgentResolve(query.ref); err == nil && inspectTreeElement(ds, e) {
			n = e
		}
	}
	offset := max(0, query.row-1) / inspectTreeRows * inspectTreeRows
	var page layout.InspectPage
	switch {
	case paint && n != nil:
		page = ds.tree.InspectPaintFor(n, inspectTreeRows)
	case paint:
		page = ds.tree.InspectPaint(offset, inspectTreeRows)
	case n != nil:
		page = ds.tree.InspectBoxesFor(n, inspectTreeRows)
	default:
		page = ds.tree.InspectBoxes(offset, inspectTreeRows)
	}
	v.Total, v.Limited, v.Layers, v.Pending = page.Total, page.Limited, page.Layers, page.Pending
	if v.Pending {
		return v
	}
	selected := query.row
	if query.ref != "" {
		selected = page.Match
		v.Missing = selected == 0
	}
	v.Start, v.End = page.Offset+1, page.Offset+len(page.Rows)
	if page.Offset > 0 {
		v.Prev = max(1, v.Start-inspectTreeRows)
	}
	if v.End < v.Total {
		v.Next = v.End + 1
	}
	rect := func(r geom.Rect) (string, string) {
		return inspectNum(r.W()) + " × " + inspectNum(r.H()), "(" + inspectNum(r.Min.X) + ", " + inspectNum(r.Min.Y) + ")"
	}
	for _, raw := range page.Rows {
		row := inspectTreeRow{
			ID: raw.ID, Parent: raw.Parent, Other: raw.Other, Layer: raw.Layer, Indent: min(10, raw.Depth) * 9,
			Kind: raw.Kind, Detail: agentClean(raw.Detail, 512), Anonymous: raw.Anonymous, Current: raw.ID == selected, model: raw.Model,
		}
		if inspectTreeElement(ds, raw.Node) {
			row.Ref, row.Label = d.AgentRef(raw.Node), inspectLabel(raw.Node)
		}
		if raw.HasRect {
			row.Size, row.At = rect(raw.Rect)
		}
		for _, c := range raw.Clips {
			size, at := rect(c.Rect)
			row.Clips = append(row.Clips, fmt.Sprintf("%s %s %s", c.Kind, at, size))
		}
		v.Rows = append(v.Rows, row)
	}
	for i := range v.Rows {
		if v.Rows[i].Current {
			v.Selected = &v.Rows[i]
			break
		}
	}
	return v
}

func (v *inspectTreeView) contains(ref string) bool {
	if v != nil && inspectRefOK(ref) {
		for _, r := range v.Rows {
			if r.Ref == ref {
				return true
			}
		}
	}
	return false
}

func (st *inspectDoc) treeAction(v *inspectTreeView, q url.Values) {
	switch {
	case q.Get("cmd") == "freeze":
		held := *v
		held.Frozen = true
		st.engine.held = &held
	case q.Get("cmd") == "resume":
		st.engine.held = nil
	case q.Has("pick"):
		if ref := q.Get("pick"); v.contains(ref) {
			q.Set("view", "element")
			q.Set("el", ref)
		}
	case q.Has("frame"):
		if n, err := strconv.Atoi(q.Get("frame")); err == nil && v.Paint {
			if n == 0 {
				st.engine.held = nil
			} else if slices.Contains(v.Damage.Frames, n) {
				held := *v
				held.Frozen = true
				held.Damage = inspectFrameDamage(v.Damage.history, n)
				st.engine.held = &held
			}
		}
	case q.Has("other"):
		id, err := strconv.Atoi(q.Get("other"))
		for _, r := range v.Rows {
			if err == nil && r.ID == id && r.Other != 0 {
				st.engine = inspectEngineQuery{row: r.Other, link: &inspectTreeLink{v.version, r.Ref}}
				if v.Paint {
					q.Set("tool", "layout")
				} else {
					q.Set("tool", "paint")
				}
				return
			}
		}
	default:
		value := q.Get("row")
		if value == "" {
			value = strings.TrimSpace(q.Get("jump"))
		}
		if id, err := strconv.Atoi(value); err == nil && id >= 1 && id <= v.Total {
			st.engine.row, st.engine.ref = id, ""
			st.engine.link = nil
			// Only the displayed window is retained. Moving beyond it
			// starts a fresh snapshot from the current layout.
			st.engine.held = nil
			if v.Frozen && id >= v.Start && id <= v.End {
				held := *v
				held.Rows = slices.Clone(v.Rows)
				for i := range held.Rows {
					held.Rows[i].Current = held.Rows[i].ID == id
				}
				held.Selected = &held.Rows[id-v.Start]
				st.engine.held = &held
			}
		}
	}
}

const inspectTreeCSS = `
#engine .damage{display:flex;align-items:center;gap:14px;flex-wrap:wrap;margin:8px 0}
#engine .viewport{position:relative;background:#80868b19;outline:1px solid #80868b;overflow:hidden}
#engine .viewport span{position:absolute;background:#f78c3380;box-sizing:border-box;border:1px solid #c86a18}
#engine .regions{flex:1;min-width:180px}
#engine .regions .bar{margin:3px 0}
#engine .regions button[aria-current]{font-weight:bold;text-decoration:underline}
#engine .layout-list input{width:64px}
#engine .layout-list td{padding:4px 6px}
#engine .layout-list .branch{border-left:1px solid #80868b66;padding-left:6px;overflow-wrap:anywhere}
#engine .layout-list .number{width:7%}
#engine .layout-list .geometry{width:19%}
#engine .layout-list .kind{width:26%}
#engine .layout-list .cross{width:10%}
#engine .layout-list .summary{padding:6px 10px;border-left:3px solid #4285db;background:#4285db14;overflow-wrap:anywhere}
#engine .layout-list .picked{display:flex;flex-wrap:wrap;align-items:flex-start;gap:12px;margin:6px 0}
#engine .layout-list .summary{flex:1;min-width:190px}
#engine .layout-list .model{max-width:100%;overflow:auto}
#engine .layout-list table{table-layout:fixed}
@media (max-width:680px){
#engine .layout-list table,#engine .layout-list tbody,#engine .layout-list thead{display:block}
#engine .layout-list tr{display:flex;flex-wrap:wrap;border-bottom:1px solid #80868b33;padding:3px 0}
#engine .layout-list td,#engine .layout-list th{display:block;box-sizing:border-box;border:0;padding:2px;overflow-wrap:anywhere}
#engine .layout-list .number{width:15%}
#engine .layout-list .geometry{width:32%}
#engine .layout-list .kind{width:35%}
#engine .layout-list .cross{width:18%}
#engine .layout-list .branch{margin-left:0!important}
#engine .layout-list td.effects{order:1;width:100%;padding-left:15%}
#engine .layout-list th.effects{display:none}
}
`

// Go to row must be the first submit button for implicit submission
// from the numeric field, including when a repaint history is present.
const inspectTreeHTML = `
{{with .Engine.Tree}}
<form class="layout-list" method="post" action="about:inspect"><input type="hidden" name="op" value="enginerow"><input type="hidden" name="document" value="{{$.Document}}">
{{if .Rows}}
<div class="bar">
<strong>{{if .Paint}}{{T "inspectpage.commands" "Paint commands"}}{{else}}{{T "inspectpage.boxes" "Layout boxes"}}{{end}} · {{.Start}}–{{.End}} / {{.Total}}</strong>
{{if .Layers}}<span>{{T "inspectpage.layers" "Layers"}} · {{.Layers}}</span>{{end}}
<input type="text" inputmode="numeric" name="jump" autocomplete="off" maxlength="6" placeholder="#" aria-label="{{T "inspectpage.go_row" "Go to row"}}">
<button type="submit">{{T "inspectpage.go_row" "Go to row"}}</button>
{{if .Prev}}<button type="submit" name="row" value="{{.Prev}}">{{T "inspectpage.previous" "Previous"}}</button>{{end}}
{{if .Next}}<button type="submit" name="row" value="{{.Next}}">{{T "inspectpage.next" "Next"}}</button>{{end}}
{{if .Frozen}}<button type="submit" name="cmd" value="resume">{{T "inspectpage.resume_updates" "Resume updates"}}</button>
{{else}}<button type="submit" name="cmd" value="freeze">{{T "inspectpage.pause_updates" "Pause updates"}}</button>{{end}}
</div>
{{end}}
{{if .Paint}}` + inspectDamageHTML + `{{end}}
{{if .Pending}}<p class="note">{{T "inspectpage.tree_pending" "Waiting for the page to produce a layout or display list."}}</p>
{{else if .Rows}}
<p class="hint">{{T "inspectpage.tree_units" "Size and position in CSS pixels before transforms and scrolling. Select an element to inspect it."}}</p>
{{if .Limited}}<p class="warn">{{T "inspectpage.tree_limit" "Only the first 16,384 entries are available."}}</p>{{end}}
{{if .Stale}}<p class="hint">{{T "inspectpage.stale_layout" "Showing the last layout while an update is pending."}}</p>{{end}}
{{if .Missing}}<p class="hint">{{T "inspectpage.no_entry" "No entry for this element in the recorded list."}}</p>{{end}}
{{$paint:=.Paint}}
{{with .Selected}}<div class="picked"><div class="summary mono">#{{.ID}} · {{.Kind}} {{.Label}} {{.Size}} {{.At}} {{.Detail}}
{{range .Clips}}<div>{{.}}</div>{{end}}</div>
{{with .BoxModel}}<div class="model">` + inspectBoxModelHTML + `</div>{{end}}</div>{{end}}
<table class="net"><thead><tr><th class="number">#</th>
<th class="kind">{{if .Paint}}{{T "inspectpage.commands" "Paint commands"}}{{else}}{{T "inspectpage.boxes" "Layout boxes"}}{{end}}</th>
<th class="geometry">{{T "inspectpage.k_size" "Size"}} · (x, y)</th>
<th class="effects">{{T "inspectpage.effects" "Effects and clips"}}</th>
<th class="cross">{{if .Paint}}{{T "inspectpage.layout_tree" "Layout tree"}}{{else}}{{T "inspectpage.paint" "Paint"}}{{end}}</th>
</tr></thead><tbody class="mono">
{{range .Rows}}<tr{{if .Current}} class="current"{{end}}>
<td class="number"><button class="link" name="row" value="{{.ID}}" type="submit"{{if .Current}} aria-current="true"{{end}}>#{{.ID}}</button>
{{if .Parent}}<br><button class="link" name="row" value="{{.Parent}}" type="submit" title="{{T "inspectpage.parent" "Parent"}}">↑{{.Parent}}</button>{{end}}</td>
<td class="kind"><div class="branch" style="margin-left:{{.Indent}}px">{{.Kind}} {{if .Anonymous}}<em>{{T "inspectpage.anonymous" "anonymous"}}</em>{{end}}
{{if .Ref}}<br><button type="submit" class="link" name="pick" value="{{.Ref}}">{{.Label}}</button>{{end}}</div></td>
<td class="geometry wrap">{{if .Size}}{{.Size}}<br>{{.At}}{{else}}—{{end}}</td>
<td class="effects wrap">{{if .Layer}}<b>L{{.Layer}}</b> {{end}}{{.Detail}}{{range .Clips}}<div>{{.}}</div>{{end}}</td>
<td class="cross">{{if .Other}}<button type="submit" class="link" name="other" value="{{.ID}}" title="{{if $paint}}{{T "inspectpage.layout_tree" "Layout tree"}}{{else}}{{T "inspectpage.paint" "Paint"}}{{end}}">→ #{{.Other}}</button>{{end}}</td>
</tr>{{end}}
</tbody></table>
{{else}}<p class="hint">{{T "inspectpage.no_entry" "No entry for this element in the recorded list."}}</p>{{end}}
</form>
{{end}}
`
