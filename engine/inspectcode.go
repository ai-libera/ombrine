package engine

import (
	"cmp"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"browser/js"
)

type inspectCodeQuery struct {
	script, function, codePage int
	selectedPC                 int // PC + 1, zero for none
	location                   int // original byte offset + 1 from Sources
}

func inspectCodeLocation(text string, line, column int) int {
	for start, end := range inspectSourceSpans(text) {
		line--
		if line != 0 {
			continue
		}
		s := text[start:end]
		if column > 1 {
			return start + utf16ToByte(s, column-1) + 1
		}
		return end - len(strings.TrimLeft(s, " \t")) + 1
	}
	return 0
}

// No compiler entry point or fallback to evaluation. Only a complete
// script with a matching identity in this window's interpreter can supply
// a listing. The same script indices are used by Sources and Debugger.
type inspectCodeView struct {
	query                   inspectCodeQuery
	revision                uint64
	ID                      int
	Choices                 []inspectScriptOption
	Functions               []js.DebugFunction
	Function                js.DebugFunction
	Page, Pages, Prev, Next int // one-based for display
	Rows                    []inspectInstruction
	Selected                *inspectInstruction
	Limited                 bool
}

type inspectInstruction struct {
	js.DebugInstruction
	Text, Before, Point, After string
	Current                    bool
}

// Show the mapped column in context. Keep the three fragments as plain
// text and let the template supply the markup. Count the prefix after
// filtering control characters so they cannot move the highlight.
func (r *inspectInstruction) fragment(line string, at int) {
	const limit = 160
	at = max(0, min(len(line), at))
	r.Text = inspectSourceSnippet(line, at, limit)
	start := inspectSourceStart(line, at, limit)
	i := len(inspectText(line[start:at], 0))
	if start > 0 {
		i += len("…")
	}
	i = min(i, len(r.Text))
	r.Before, r.Point, r.After = r.Text[:i], "", r.Text[i:]
	// Extend the marker through a name or number to keep it legible.
	for j, c := range r.After {
		word := unicode.IsLetter(c) || unicode.IsDigit(c) || c == '_' || c == '$'
		if unicode.IsSpace(c) || j > 0 && !word {
			break
		}
		r.Point = r.After[:j+utf8.RuneLen(c)]
		if !word {
			break
		}
	}
	r.After = r.After[len(r.Point):]
}

func inspectCode(d *Doc, query inspectCodeQuery, snap *inspectSnap, last *inspectCodeView) *inspectCodeView {
	v := &inspectCodeView{query: query, ID: query.script, Limited: snap.SourcesLimited}
	if len(snap.Sources) == 0 {
		return v
	}
	rt := scriptRuntime(d.ds)
	if rt != nil {
		v.revision = rt.DebugBytecodeRevision()
	}
	// The source log only appends within this document. On an unchanged
	// tick reuse the immutable listing, including its source fragments.
	if last != nil && last.query == query && last.revision == v.revision &&
		len(last.Choices) == len(snap.Sources) && (!snap.SourcesLimited || last.Limited) {
		return last
	}
	for i, s := range snap.Sources {
		v.Choices = append(v.Choices, inspectScriptOption{i + 1, agentClean(s.Name, 256), inspectSize(int64(s.Size)), s.Inline, s.Module})
	}
	if v.ID < 1 || v.ID > len(snap.Sources) {
		v.ID = 1
	}
	src := snap.Sources[v.ID-1]
	if rt == nil || src.SourceID == ([32]byte{}) {
		return v
	}
	var code js.DebugBytecode
	if query.location > 0 {
		code = rt.DebugBytecodeAt(src.SourceID, src.Text, query.location-1)
		query.selectedPC = code.MatchPC + 1
	} else {
		code = rt.DebugBytecode(src.SourceID, src.Text, query.function, query.codePage)
	}
	if !code.Found {
		return v
	}
	v.Limited = v.Limited || code.Truncated
	v.Functions = code.Functions
	for i := range v.Functions {
		f := &v.Functions[i]
		f.Name = agentClean(f.Name, 128)
	}
	v.Function = v.Functions[code.Function]
	v.Pages = code.Pages
	if v.Pages > 0 {
		v.Page = code.Page + 1
		v.Prev = v.Page - 1
		if v.Page < v.Pages {
			v.Next = v.Page + 1
		}
	}
	for _, inst := range code.Rows {
		inst.Name = agentClean(inst.Name, 128)
		v.Rows = append(v.Rows, inspectInstruction{DebugInstruction: inst, Current: query.selectedPC == inst.PC+1})
	}
	for i := range v.Rows {
		if v.Rows[i].Current {
			v.Selected = &v.Rows[i]
		}
	}
	return v
}

// Resolve the displayed source fragments in one forward scan, even for
// minified scripts with long lines and non-monotone instruction offsets.
// Called off the inspected loop, after the snapshot is complete.
func (v *inspectCodeView) snippets(text string) {
	var order []*inspectInstruction
	for i := range v.Rows {
		row := &v.Rows[i]
		if row.Line > 0 && row.Column > 0 {
			order = append(order, row)
		}
	}
	slices.SortFunc(order, func(a, b *inspectInstruction) int {
		if a.Line != b.Line {
			return cmp.Compare(a.Line, b.Line)
		}
		return cmp.Compare(a.Column, b.Column)
	})
	for line, src := range inspectSourceLines(text) {
		if len(order) == 0 {
			break
		}
		at, col := 0, 1
		for len(order) > 0 && order[0].Line == line {
			r := order[0]
			at += utf16ToByte(src[at:], r.Column-col)
			col = r.Column
			r.fragment(src, at)
			order = order[1:]
		}
	}
}

func (v *inspectCodeView) signature(h *fnvHash) {
	h.int(int64(v.ID))
	h.int(int64(v.Function.Index))
	h.int(int64(v.Page))
	h.int(int64(v.Pages))
	h.bool(v.Limited)
	// Code words, names and locations for a given function are immutable.
	// Lazy compilation can fill in its body and add nested functions.
	for _, f := range v.Functions {
		h.int(int64(f.Words))
		h.bool(f.Lazy, f.Truncated)
	}
	if v.Selected != nil {
		h.int(int64(v.Selected.PC + 1))
	}
}

func (st *inspectDoc) codeAction(v *inspectCodeView, q url.Values) {
	if v.ID < 1 || v.ID > len(st.snap.Sources) {
		return
	}
	next := inspectCodeQuery{script: v.ID, function: v.Function.Index}
	if q.Has("script") {
		if id, err := strconv.Atoi(q.Get("script")); err == nil && id >= 1 && id <= len(v.Choices) {
			st.engine.inspectCodeQuery = inspectCodeQuery{script: id}
		}
		return
	}
	if q.Has("function") {
		if idx, err := strconv.Atoi(q.Get("function")); err == nil && idx >= 0 && idx < len(v.Functions) {
			next.function = idx
			st.engine.inspectCodeQuery = next
		}
		return
	}
	if q.Has("page") {
		if n, err := strconv.Atoi(q.Get("page")); err == nil && n >= 1 && n <= v.Pages {
			next.codePage = n - 1
			st.engine.inspectCodeQuery = next
		}
		return
	}
	open := func(line, col int) {
		st.source = inspectSourceState{id: v.ID, line: max(1, line), column: max(1, col), query: st.source.query}
		q.Set("view", "sources")
	}
	if q.Get("cmd") == "source" {
		open(v.Function.Line, v.Function.Column)
		return
	}
	action := "sourcepc"
	if q.Has("branch") {
		action = "branch"
	}
	pc, err := strconv.Atoi(q.Get(action))
	if err != nil {
		return
	}
	for _, r := range v.Rows {
		if r.PC != pc {
			continue
		}
		if action == "sourcepc" && r.Line > 0 {
			open(r.Line, r.Column)
		} else if action == "branch" && r.TargetPage >= 0 && r.TargetPage < v.Pages && r.Target >= 0 {
			next.codePage, next.selectedPC = r.TargetPage, r.Target+1
			st.engine.inspectCodeQuery = next
		}
		return
	}
}

const inspectCodeCSS = `
#bytecode .bar form{flex:1;min-width:260px}
#bytecode .bar select{width:100%;max-width:500px;min-width:0}
#bytecode mark{background:#ffdf88;color:#332300;border-radius:2px}
#bytecode table{table-layout:fixed}
#bytecode .pc{width:10%}
#bytecode .opcode{width:23%}
#bytecode .operands{width:21%}
@media (max-width:620px){
#bytecode table,#bytecode tbody,#bytecode thead{display:block}
#bytecode tr{display:flex;flex-wrap:wrap;border-bottom:1px solid #80868b33;padding:3px 0}
#bytecode td,#bytecode th{display:block;box-sizing:border-box;border:0;padding:2px;overflow-wrap:anywhere}
#bytecode .pc{width:15%}
#bytecode .opcode{width:46%}
#bytecode .operands{width:39%}
#bytecode td.source{width:100%;padding-left:15%}
#bytecode th.source{display:none}
}
`

const inspectCodeHTML = `
{{with .Engine.Code}}<section id="bytecode">
{{if .Choices}}
<div class="bar">
<form method="post" action="about:inspect" data-apply="change"><input type="hidden" name="op" value="codescript"><input type="hidden" name="document" value="{{$.Document}}">
<select name="script" data-id="{{.ID}}" aria-label="{{T "inspectpage.t_scripts" "Scripts"}}">
{{$id:=.ID}}{{range .Choices}}<option value="{{.ID}}"{{if eq .ID $id}} selected{{end}}>#{{.ID}} {{if .Inline}}{{T "inspectpage.src_inline" "Inline"}} · {{end}}{{if .Module}}ESM · {{end}}{{.Name}} ({{.Size}})</option>{{end}}</select></form>
{{if .Functions}}<form method="post" action="about:inspect" data-apply="change"><input type="hidden" name="op" value="codefunction"><input type="hidden" name="document" value="{{$.Document}}">
<select name="function" data-id="{{.ID}}-{{.Function.Index}}" aria-label="{{T "inspectpage.function" "Function"}}">
{{$fn:=.Function.Index}}{{range .Functions}}<option value="{{.Index}}"{{if eq .Index $fn}} selected{{end}}>#{{.Index}} {{if eq .Index 0}}{{T "inspectpage.script_body" "Script body"}}{{else if .Name}}{{.Name}}{{else}}{{T "inspectpage.anonymous" "anonymous"}}{{end}} · {{.Line}}:{{.Column}}{{if .Lazy}} · {{T "inspectpage.lazy" "uncompiled"}}{{end}}</option>{{end}}
</select></form>{{end}}</div>
<form method="post" action="about:inspect"><input type="hidden" name="op" value="enginecode"><input type="hidden" name="document" value="{{$.Document}}">
<div class="bar">
<button type="submit" name="cmd" value="source">{{T "inspectpage.open_source" "Open in Sources"}}</button>
{{if .Rows}}
{{if .Prev}}<button type="submit" name="page" value="{{.Prev}}">{{T "inspectpage.previous" "Previous"}}</button>{{end}}
<span>{{.Page}} / {{.Pages}}</span>
{{if .Next}}<button type="submit" name="page" value="{{.Next}}">{{T "inspectpage.next" "Next"}}</button>{{end}}
<span>{{T "inspectpage.code_counts" "Words {n} · Parameters {p} · Locals {l}" "n" .Function.Words "p" .Function.Params "l" .Function.Locals}}</span>
{{end}}</div>
{{if .Limited}}<p class="warn">{{T "inspectpage.code_limit" "Capture limit reached. Some scripts or instructions were omitted."}}</p>{{end}}
{{if .Rows}}
<p class="hint">{{T "inspectpage.code_explain" "PC is the word offset. Fused instructions retain their component entries. Follow an arrow to a jump target or select a source position."}}</p>
{{with .Selected}}<div class="mono wrap">→ PC {{.PC}} · {{.Opcode}} {{.Operands}} {{.Name}} · {{.Line}}:{{.Column}} {{.Text}}</div>{{end}}
<table class="net"><thead><tr><th class="pc">PC</th><th class="opcode">{{T "inspectpage.opcode" "Opcode"}}</th><th class="operands">{{T "inspectpage.operands" "Operands"}}</th><th class="source">{{T "inspectpage.sources" "Sources"}}</th></tr></thead>
<tbody class="mono">{{range .Rows}}<tr{{if .Current}} class="current" aria-current="true"{{end}}>
<td class="pc wrap">{{.PC}}</td><td class="opcode wrap">{{.Opcode}}</td><td class="operands wrap">{{.Operands}}{{if .Name}} <strong>{{.Name}}</strong>{{end}}{{if ge .Target 0}} <button class="link" type="submit" name="branch" value="{{.PC}}">→ {{.Target}}</button>{{end}}</td>
<td class="source wrap">{{if .Line}}<button class="link" type="submit" name="sourcepc" value="{{.PC}}">{{.Line}}:{{.Column}}</button> {{.Before}}{{if .Point}}<mark>{{.Point}}</mark>{{end}}{{.After}}{{end}}</td>
</tr>{{end}}</tbody></table>
{{else if .Function.Lazy}}<p class="note">{{T "inspectpage.code_lazy" "The interpreter has not compiled this function yet. It will appear when the page calls it."}}</p>
{{else}}<p class="note">{{T "inspectpage.code_missing" "No bytecode captured for this script. Only complete scripts compiled in this window are available."}}</p>{{end}}
</form>
{{else}}<p class="note">{{if $.JS}}{{T "inspectpage.no_scripts" "No scripts captured for this page."}}{{else}}{{T "inspectpage.js_off" "JavaScript is off for this site"}}{{end}}</p>{{end}}
</section>{{end}}
`
