package engine

import (
	"net/url"
	"strconv"
)

// The engine panels share an ordinary about:inspect view. Only the tool
// name travels in the URL. Positions and selections refer to one generation
// of one target and stay in the inspector, never in history.
type inspectEngineQuery struct {
	row  int
	held *inspectTreeView
	ref  string
	link *inspectTreeLink
	inspectCodeQuery
}

func inspectTool(q url.Values) string {
	if inspectViewName(q) != "engine" {
		return ""
	}
	switch tool := q.Get("tool"); tool {
	case "paint", "bytecode", "gc", "budgets", "diagnostics":
		return tool
	}
	return "layout"
}

type inspectEngineView struct {
	Tool        string
	Tree        *inspectTreeView
	Code        *inspectCodeView
	Budgets     inspectBudgetView
	Diagnostics inspectDiagnostics
	jsBytes     int64
}

// Runs on the top document's loop. Only the selected panel takes a
// snapshot. No DOM, layout, VM or graphics objects cross to the other loop.
func inspectEngineTake(d *Doc, tool string, query inspectEngineQuery, snap *inspectSnap, last *inspectCodeView) *inspectEngineView {
	if d.ds == nil || d.ds.parent != nil || d.ds.unloaded || agentInternal(d.ds) {
		return nil
	}
	v := &inspectEngineView{Tool: tool}
	switch tool {
	case "layout", "paint":
		v.Tree = inspectTree(d, tool == "paint", query)
	case "bytecode":
		snap.Sources, snap.SourcesLimited = inspectSources(d)
		snap.SourcesReady = true
		v.Code = inspectCode(d, query.inspectCodeQuery, snap, last)
	case "gc":
		if rt := scriptRuntime(d.ds); rt != nil {
			v.jsBytes = rt.MemoryUsage()
		}
	case "budgets":
		v.Budgets = inspectBudgets(d)
	case "diagnostics":
		v.Diagnostics = inspectDiagnose(d)
	}
	return v
}

func (v *inspectEngineView) signature(h *fnvHash, gc *inspectGCMonitor) {
	if v == nil {
		return
	}
	h.str(v.Tool)
	switch v.Tool {
	case "layout", "paint":
		v.Tree.signature(h)
	case "bytecode":
		v.Code.signature(h)
	case "gc":
		h.int(gc.seq)
		h.bool(gc.paused)
	case "budgets":
		v.Budgets.hash(h)
	case "diagnostics":
		v.Diagnostics.signature(h)
	}
}

// All commands here are navigation within static data. Even a jump to
// source uses the captured text and never loads a URL or calls page code.
func (st *inspectDoc) engineAction(tgt InspectTarget, q, before url.Values) {
	if st == nil || tgt == nil || !st.snap.Answered || st.snap.Internal || st.snap.page != tgt.Page() ||
		q.Get("document") != strconv.FormatUint(st.document, 10) {
		return
	}
	op := lastValue(q["op"])
	if op == "engine" {
		tool := lastValue(q["tool"])
		q.Set("view", "engine")
		q.Set("tool", tool)
		st.engine = inspectEngineQuery{}
		switch inspectViewName(before) {
		case "element":
			if el := st.snap.El; el != nil && !el.InFrame && (tool == "layout" || tool == "paint") {
				st.engine.ref = el.Ref
			}
		case "sources":
			if tool == "bytecode" {
				script, line, column := st.generatedSource(st.source.id, st.source.line, st.source.column)
				st.engine.script = script
				if script > 0 && line > 0 {
					src := st.snap.Sources[script-1]
					st.engine.location = inspectCodeLocation(src.Text, line, column)
				}
			}
		}
		return
	}
	v := st.snap.Engine
	if v == nil || v.Tool != inspectTool(before) || v.Tool != inspectTool(q) {
		return
	}
	switch op {
	case "enginerow":
		if v.Tree != nil {
			st.treeAction(v.Tree, q)
		}
	case "enginecode", "codescript", "codefunction":
		if v.Code != nil {
			st.codeAction(v.Code, q)
		}
	case "enginegc":
		if v.Tool == "gc" {
			st.gc.action(q.Get("cmd"))
		}
	}
}

const inspectEngineTab = `<button type="submit" name="view" value="engine"{{if eq .View "engine"}} class="on" aria-current="page"{{end}}>{{T "inspectpage.engine" "Engine"}}</button>`

const inspectEngineHTML = `
{{if eq .View "engine"}}<section id="engine">
<form class="tools" method="post" action="about:inspect" aria-label="{{T "inspectpage.engine" "Engine"}}">
<input type="hidden" name="op" value="engine"><input type="hidden" name="document" value="{{.Document}}">
<button type="submit" name="tool" value="layout"{{if eq .Tool "layout"}} aria-current="page"{{end}}>{{T "inspectpage.layout_tree" "Layout tree"}}</button>
<button type="submit" name="tool" value="paint"{{if eq .Tool "paint"}} aria-current="page"{{end}}>{{T "inspectpage.paint" "Paint"}}</button>
<button type="submit" name="tool" value="bytecode"{{if eq .Tool "bytecode"}} aria-current="page"{{end}}>{{T "inspectpage.bytecode" "Bytecode"}}</button>
<button type="submit" name="tool" value="gc"{{if eq .Tool "gc"}} aria-current="page"{{end}}>{{T "inspectpage.gc" "Garbage collection"}}</button>
<button type="submit" name="tool" value="budgets"{{if eq .Tool "budgets"}} aria-current="page"{{end}}>{{T "inspectpage.budgets" "Resource budgets"}}</button>
<button type="submit" name="tool" value="diagnostics"{{if eq .Tool "diagnostics"}} aria-current="page"{{end}}>{{T "inspectpage.diagnostics" "Diagnostics"}}</button>
</form>
{{if .Engine}}
{{if .Engine.Tree}}` + inspectTreeHTML + `{{end}}
{{if .Engine.Code}}` + inspectCodeHTML + `{{end}}
{{if eq .Tool "gc"}}` + inspectGCHTML + `{{end}}
{{if eq .Tool "budgets"}}` + inspectBudgetsHTML + `{{end}}
{{if eq .Tool "diagnostics"}}` + inspectDiagnosticsHTML + `{{end}}
{{end}}
</section>{{end}}
`

const inspectEngineCSS = `
#engine{font-size:13px}
#engine .tools{display:flex;flex-wrap:wrap;gap:4px;margin:0 0 8px;border-bottom:1px solid #dadce0}
#engine .tools button{background:transparent;color:inherit;border:0;border-bottom:3px solid transparent;border-radius:0;font:inherit;padding:5px 10px;cursor:pointer}
#engine .tools button:hover,#engine tr:hover{background:#80868b17}
#engine .tools button[aria-current]{color:#145dbb;border-color:#1a73e8;font-weight:bold}
#engine .bar form{flex-wrap:wrap;max-width:100%}
#engine select{width:380px;max-width:100%;font-size:13px}
#engine h2{font-size:14px;margin:10px 0 6px}
#engine .mono,#engine .mono button.link{font:12px/1.45 monospace}
#engine .wrap{overflow-wrap:anywhere;white-space:pre-wrap}
#engine button.link{text-align:left;overflow-wrap:anywhere}
#engine .bar button:not(.link),#engine .bar input,#engine .bar select{box-sizing:border-box;font:inherit;color:inherit;background:#f8f9fa;border:1px solid #bdc1c6;border-radius:4px;padding:4px 8px}
#engine .bar button:not(.link):hover{background:#e8eaed;cursor:pointer}
#engine .bar input{background:#fff}
#engine .bar{gap:8px;background:transparent}
#engine tr.current{background:#d3e3fd}
#engine .facts{display:flex;gap:8px;flex-wrap:wrap;margin:8px 0}
#engine .fact{padding:7px 10px;background:#80868b12;border-radius:5px;min-width:100px;flex:1}
#engine .fact strong{display:block;font-size:15px;margin-top:3px}
@media (max-height:360px) and (min-width:660px){
#engine .bar{margin:4px 0}
#engine .tools{margin-bottom:4px}
#engine .tools button{padding:3px 8px}
#engine .hint{margin:4px 0}
}
@media (prefers-color-scheme: dark){
:root #engine .tools{border-color:#5f6368}
:root #engine .tools button[aria-current]{color:#8ab4f8;border-color:#8ab4f8}
:root #engine .bar button:not(.link),:root #engine .bar select,:root #engine .bar input{background:#292a2d;border-color:#5f6368}
:root #engine .bar button:not(.link):hover{background:#3c4043}
:root #engine tr.current{background:#394457}
}
` + inspectGCCSS + inspectTreeCSS + inspectBudgetCSS + inspectCodeCSS
