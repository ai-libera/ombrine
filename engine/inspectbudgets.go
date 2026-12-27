package engine

import (
	"image"
	"math"
	"strconv"

	"browser/internal/i18n"
	"browser/js"
)

// Only scalar accounting data crosses to the inspector. Reading the
// counters never forces layout, a heap walk or a DOM budget recount.
type inspectBudgetView struct{ Groups []inspectBudgetGroup }

type inspectBudgetGroup struct {
	Name string
	Rows []inspectBudgetRow
}

type inspectBudgetRow struct {
	Name        string
	Used, Limit int64 // bytes unless Count; a zero limit has no bar
	Count       bool
}

func (v inspectBudgetView) hash(h *fnvHash) {
	for _, g := range v.Groups {
		h.int(int64(len(g.Rows)))
		for _, r := range g.Rows {
			h.str(r.Name)
			h.int(r.Used)
			h.int(r.Limit)
		}
	}
}

func (r inspectBudgetRow) amount(n int64) string {
	if n < 0 {
		return "—"
	}
	if r.Count {
		return strconv.FormatInt(n, 10)
	}
	return inspectSize(n)
}

func (r inspectBudgetRow) Value() string { return r.amount(r.Used) }
func (r inspectBudgetRow) Budget() string {
	if r.Limit <= 0 {
		return "—"
	}
	return r.amount(r.Limit)
}

// Keep the bar inside its track even if the current viewport alone
// exceeds a tile cache target. Text retains the uncapped percentage.
func (r inspectBudgetRow) Fill() int {
	if r.Limit <= 0 || r.Used <= 0 {
		return 0
	}
	return max(1, int(min(100., 100*float64(r.Used)/float64(r.Limit))))
}

func (r inspectBudgetRow) Percent() string {
	if r.Limit <= 0 || r.Used < 0 {
		return "—"
	}
	n := 100 * float64(r.Used) / float64(r.Limit)
	if n > 0 && n < 1 {
		return "<1%"
	}
	return strconv.FormatFloat(math.Floor(n), 'f', 0, 64) + "%"
}

func inspectBudgets(d *Doc) inspectBudgetView {
	ds := d.ds
	if ds == nil || ds.unloaded || ds.parent != nil || agentInternal(ds) {
		return inspectBudgetView{}
	}
	p := ds.p
	weight, nodes := p.domBudget.Usage()
	wlim, nlim := p.domBudget.Limits()
	tab := inspectBudgetGroup{Name: i18n.T("budget.tab", "Tab including frames"), Rows: []inspectBudgetRow{
		{i18n.T("budget.dom", "DOM weight"), weight, wlim, false},
		{i18n.T("inspectpage.nodes", "DOM nodes"), nodes, nlim, true},
		{i18n.T("budget.images", "Decoded images"), p.mem.imgBytes.Load(), pageImageBudget.Load(), false},
		{i18n.T("budget.fonts", "Web fonts"), p.mem.fontBytes.Load(), pageFontBudget.Load(), false},
	}}
	doc := inspectBudgetGroup{Name: i18n.T("budget.doc", "Top document")}
	if rt := scriptRuntime(ds); rt != nil {
		doc.Rows = append(doc.Rows,
			inspectBudgetRow{"JavaScript", rt.MemoryUsage(), rt.MemoryLimit(), false},
			inspectBudgetRow{i18n.T("budget.code", "Recorded bytecode and positions"), int64(rt.DebugBytecodeBytes()), int64(js.DebugBytecodeLimit), false},
		)
	}
	var fetched int64
	if b := docBytesOf(ds.ctx); b != nil {
		fetched = b.n.Load()
	}
	doc.Rows = append(doc.Rows,
		inspectBudgetRow{i18n.T("budget.source", "Recorded source text"), int64(ds.sources.bytes), inspectSourceTotal, false},
		inspectBudgetRow{i18n.T("budget.paint", "Image paint cache"), ds.pcache.bytes, paintCacheMax.Load(), false},
		inspectBudgetRow{i18n.T("budget.requests", "Subresource requests"), int64(ds.resCount), maxResourcesPerDoc, true},
		inspectBudgetRow{i18n.T("budget.bodies", "Subresource response bodies"), fetched, maxBytesPerDoc, false},
		inspectBudgetRow{i18n.T("budget.passes", "Layout passes"), int64(ds.layouts), 0, true},
	)
	if ds.tree != nil {
		_, _, hits := ds.tree.ReuseStats()
		doc.Rows = append(doc.Rows, inspectBudgetRow{i18n.T("budget.hits", "Cache hits in last layout"), int64(hits), 0, true})
	}
	// Each low-resolution band has the same RGBA geometry (lowres.go).
	tc := &p.tiles
	low := int64(len(tc.low)) * int64(tc.lowWidth()) * tileBandDev * 4
	render := inspectBudgetGroup{Name: i18n.T("budget.render", "Tab rendering"), Rows: []inspectBudgetRow{
		{i18n.T("budget.tiles", "Tile cache"), int64(tc.bytes), tileBudget.Load(), false},
		{i18n.T("budget.low", "Low-resolution tiles"), low, lowBudget.Load(), false},
		{i18n.T("budget.scratch", "Tile paint scratch buffer"), int64(cap(tc.scratch)), 0, false},
		{i18n.T("budget.frames", "Frame buffers"), inspectFrameBytes(p), 0, false},
	}}
	return inspectBudgetView{Groups: []inspectBudgetGroup{tab, doc, render}}
}

// Count the page-owned viewport buffers (framemem.go). Avoid ReadFrame,
// which consumes damage for the UI, and never wait for presentation.
func inspectFrameBytes(p *Page) int64 {
	bytes := func(img *image.RGBA) int64 {
		if img == nil {
			return 0
		}
		return int64(cap(img.Pix))
	}
	cp := &p.comp
	if !cp.mu.TryLock() {
		return -1
	}
	defer cp.mu.Unlock()
	total := bytes(p.frame) + bytes(cp.prev) + bytes(cp.buf)
	if p.vv.on {
		if !p.vv.mu.TryLock() {
			return -1
		}
		total += bytes(p.vv.out)
		p.vv.mu.Unlock()
	}
	return total
}

const inspectBudgetCSS = `
#budgets .bars{width:24%}
#budgets th[scope=row]{color:inherit;overflow-wrap:anywhere}
#budgets .share{display:flex;align-items:center;gap:6px;justify-content:flex-end}
#budgets .track{flex:1}
#budgets .span{left:0}
#budgets .amount{white-space:nowrap;text-align:right}
`

const inspectBudgetsHTML = `{{with .Engine.Budgets}}{{if .Groups}}<section id="budgets">
<p class="hint">{{T "budget.note" "DOM and JavaScript usage are estimates. The paint cache is included in decoded images. Tile budgets are eviction targets."}}</p>
{{range .Groups}}<section class="detail"><h2>{{.Name}}</h2>
<table class="net" aria-label="{{.Name}}"><thead><tr>
<th scope="col">{{T "budget.resource" "Resource"}}</th>
<th scope="col" class="amount">{{T "budget.used" "Used"}}</th>
<th scope="col" class="amount">{{T "budget.limit" "Budget"}}</th>
<th scope="col" class="bars amount">{{T "budget.share" "Used %"}}</th>
</tr></thead><tbody>{{range .Rows}}<tr>
<th scope="row">{{.Name}}</th><td class="amount">{{.Value}}</td><td class="amount">{{.Budget}}</td>
<td><div class="share">{{if gt .Limit 0}}<div class="track" aria-hidden="true">{{if .Fill}}<div class="span{{if ge .Used .Limit}} live{{end}}" style="width:{{.Fill}}%"></div>{{end}}</div>{{end}}{{.Percent}}</div></td>
</tr>{{end}}</tbody></table></section>{{end}}
</section>{{end}}{{end}}`
