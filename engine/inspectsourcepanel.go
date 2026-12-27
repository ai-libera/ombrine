package engine

import (
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// Source selections and search terms stay in the inspector, out of history.
type inspectSourceState struct {
	id, line, column int
	// A paused frame can be on the second of several generated lines
	// for one original. Keep that exact location until another selection.
	mappedLine, mappedColumn int
	query                    string
	searching                bool
	view                     *inspectSourceData
	mapEditing               bool
	mapDraft                 string // only for this script in this document
	mapIssue                 inspectMapIssue
	pretty                   *inspectPrettyView
	prettyFailed             bool
}

type inspectScriptOption struct {
	ID             int
	Name, Size     string
	Inline, Module bool
}

func (s inspectScriptOption) OriginalScript() int { return inspectOriginalScript(s.ID) }

type inspectSourcePanel struct {
	inspectSourceData
	inspectMapPanel
	Choices                      []inspectScriptOption
	Search                       string
	Searching, Limited, CanTrace bool
}

func (st *inspectDoc) sourcePanel() inspectSourcePanel {
	s := &st.source
	scripts, ids := st.sourceCatalog()
	// Scripts are appended within a document. Don't rescan them when
	// unrelated console messages cause a refresh.
	if s.view == nil {
		if s.pretty != nil && s.id >= 1 && s.id <= len(st.snap.Sources) {
			// Only the copy returned by sourceCatalog is formatted.
			scripts[s.id-1].Text = s.pretty.text
		}
		var query string
		if s.searching {
			query = s.query
		}
		view := inspectSourceView(scripts, slices.Index(ids, s.id)+1, s.line, query, s.column)
		if view.ID != 0 {
			// Translate positions in this list to stable selection IDs.
			view.ID = ids[view.ID-1]
			for i := range view.Lines {
				view.Lines[i].ID = view.ID
			}
			for i := range view.Matches {
				hit := &view.Matches[i]
				hit.ID = ids[hit.ID-1]
			}
		}
		s.id, s.line = view.ID, view.Line
		s.view = &view
	}
	panel := inspectSourcePanel{
		inspectSourceData: *s.view, inspectMapPanel: st.sourceMapPanel(s.id, s.line),
		Search: s.query, Searching: s.searching, Limited: st.snap.SourcesLimited,
	}
	panel.CanTrace = panel.CanMap && panel.GeneratedLine > 0
	for i, src := range scripts {
		panel.Choices = append(panel.Choices, inspectScriptOption{ids[i], agentClean(src.Name, 256), inspectSize(int64(src.Size)), src.Inline, src.Module})
	}
	// Breakpoints can change independently of the cached source text.
	if st.activePoints() && len(panel.Lines) != 0 {
		panel.Lines = slices.Clone(panel.Lines)
		st.markSourcePoints(panel.Lines)
	}
	return panel
}

func (st *inspectDoc) traceScript() int {
	if st.step < 0 || st.step >= len(st.snap.Steps) {
		return 0
	}
	step := st.snap.Steps[st.step]
	if step.Line < 1 || step.SourceID == ([32]byte{}) {
		return 0
	}
	return st.scriptIndex(step.SourceID)
}

func (st *inspectDoc) sourceAction(tgt InspectTarget, q url.Values) {
	if st == nil || !st.snap.Scripting || st.snap.Internal {
		return
	}
	s := &st.source
	if inspectViewName(q) == "debug" && lastValue(q["cmd"]) == "source" {
		if st.traceScript() != 0 {
			step := st.snap.Steps[st.step]
			if st.openSource(step.SourceID, step.Line, step.Column) {
				q.Set("view", "sources")
			}
		}
		return
	}
	if inspectViewName(q) != "sources" || s.view == nil {
		return
	}
	switch lastValue(q["op"]) {
	case "srcmap":
		st.sourceMapAction(q)
	case "srcsearch":
		s.query = inspectSourceQuery(strings.TrimSpace(lastValue(q["term"])))
		s.searching = s.query != ""
	case "srcfile":
		id, err := strconv.Atoi(lastValue(q["script"]))
		_, ids := st.sourceCatalog()
		if err != nil || !slices.Contains(ids, id) {
			return
		}
		*s = inspectSourceState{id: id, line: 1, query: s.query}
	case "srcmatch":
		idx, err := strconv.Atoi(lastValue(q["match"]))
		if err != nil || idx < 0 || idx >= len(s.view.Matches) {
			return
		}
		hit := s.view.Matches[idx]
		if (s.pretty != nil || s.mapEditing) && hit.ID == s.id {
			s.line, s.column, s.searching = hit.Line, hit.Column, false
			break
		}
		*s = inspectSourceState{id: hit.ID, line: hit.Line, column: hit.Column, query: s.query}
	case "srcline", "srcgoto":
		line, err := strconv.Atoi(strings.TrimSpace(lastValue(q["line"])))
		if err != nil || line < 1 {
			return
		}
		s.line, s.column, s.searching = min(line, s.view.Total), 0, false
		s.mappedLine, s.mappedColumn = 0, 0
	case "srctrace":
		script, line, _ := st.generatedSource(s.id, s.line, s.column)
		if script < 1 || line < 1 || q.Get("script") != strconv.Itoa(s.id) ||
			q.Get("line") != strconv.Itoa(s.line) || q.Get("generatedLine") != strconv.Itoa(line) {
			return
		}
		src := st.snap.Sources[script-1]
		if src.SourceID == ([32]byte{}) {
			return
		}
		if st.armLine(tgt, q, src.SourceID, line) {
			q.Set("view", "debug")
		}
	}
	s.view = nil
}

const inspectSourcesHTML = `
{{if eq .View "sources"}}<section id="sources">
{{with .Sources}}
{{if .Choices}}
<form class="find" action="about:inspect" method="post"><input type="hidden" name="op" value="srcsearch">
<input type="text" name="term" value="{{.Search}}" autocomplete="off" spellcheck="false" maxlength="256" placeholder="{{T "inspectpage.search_scripts" "Search all scripts"}}" aria-label="{{T "inspectpage.search_scripts" "Search all scripts"}}">
<button type="submit">{{T "inspectpage.find" "Find"}}</button></form>
{{if .Searching}}
<form class="log" action="about:inspect" method="post"><input type="hidden" name="op" value="srcmatch">
{{range $i,$hit:=.Matches}}<div class="e"><button class="link" type="submit" name="match" value="{{$i}}">{{if .OriginalScript}}#{{.OriginalScript}} · {{T "inspectmap.original" "Original source"}}{{else}}#{{.ID}}{{end}} · {{.Name}} · {{.Line}}:{{.Column}}</button><pre>{{.Text}}</pre></div>
{{else}}<p class="note">{{T "inspectpage.src_none" "No matching lines."}}</p>{{end}}
{{if .More}}<p class="hint">{{T "inspectpage.src_more" "Showing the first 64 matching lines."}}</p>{{end}}</form>
{{end}}
<div class="bar">
<form action="about:inspect" method="post" data-apply="change"><input type="hidden" name="op" value="srcfile">
<select name="script" data-id="{{.ID}}" aria-label="{{T "inspectpage.t_scripts" "Scripts"}}">
{{$selected:=.ID}}{{range .Choices}}<option value="{{.ID}}"{{if eq .ID $selected}} selected{{end}}>{{if .OriginalScript}}#{{.OriginalScript}} · {{T "inspectmap.original" "Original source"}} · {{else}}#{{.ID}} {{end}}{{if .Inline}}{{T "inspectpage.src_inline" "Inline"}} · {{end}}{{if .Module}}ESM · {{end}}{{.Name}} ({{.Size}})</option>{{end}}</select></form>
<form action="about:inspect" method="post"><input type="hidden" name="op" value="srcgoto">
<input type="text" name="line" value="{{.Line}}" maxlength="8" aria-label="{{T "inspectpage.goto_line" "Go to line"}}"> / {{.Total}}
<button type="submit">{{T "inspectpage.goto_line" "Go to line"}}</button></form>
<form method="post" action="about:inspect"><input type="hidden" name="op" value="engine"><input type="hidden" name="document" value="{{$.Document}}">
<button type="submit" name="tool" value="bytecode"{{if or $.Paused (and .Original (not .GeneratedLine))}} disabled{{end}}>{{T "inspectpage.bytecode" "Bytecode"}}</button></form>
{{if and .CanTrace (or (not $.Paused) $.Breakpoint)}}<form class="trace" action="about:inspect" method="post"><input type="hidden" name="op" value="srctrace"><input type="hidden" name="document" value="{{$.Document}}">
<input type="hidden" name="script" value="{{.ID}}"><input type="hidden" name="line" value="{{.Line}}"><input type="hidden" name="generatedLine" value="{{.GeneratedLine}}">
` + inspectLineOptionsHTML + `
<button type="submit" name="mode" value="pause">{{if $.SelectedPoint}}{{T "inspectdebug.update" "Update breakpoint on line {n}" "n" .Line}}{{else}}{{T "inspectpage.line_pause" "Pause on line {n}" "n" .Line}}{{end}}</button>
{{if $.SelectedPoint}}<button type="submit" name="mode" value="drop">{{if and $.Paused (not $.Multiple)}}{{T "inspectpage.break_resume_remove" "Remove and resume"}}{{else}}{{T "inspectpage.break_remove" "Remove breakpoint"}}{{end}}</button>{{end}}
{{if not (or $.Paused $.Breakpoint)}}<button type="submit">{{T "inspectpage.src_record" "Record from line {n}" "n" .Line}}</button>{{end}}
{{if not (or $.Paused $.Breakpoint)}}<label><input type="checkbox" name="once" value="1"> {{T "inspectpage.pause_once" "Pause only once"}}</label>{{end}}</form>{{end}}</div>
<p class="hint" style="word-break:break-all">{{if .Original}}{{T "inspectmap.original" "Original source"}}{{else}}#{{.ID}}{{end}} · {{.Name}}</p>
` + inspectMapHTML + `
{{if or .Limited .Truncated}}<p class="warn">{{T "inspectpage.src_limit" "Source limit reached. Some code was omitted."}}</p>{{end}}
<form class="log" action="about:inspect" method="post"><input type="hidden" name="op" value="srcline">
{{if .Prev}}<button class="link" type="submit" name="line" value="{{.Prev}}">{{T "inspectpage.previous" "Previous"}}</button>{{end}}
{{range .Lines}}<div class="e{{if .Selected}} current{{end}}"><button type="submit" class="link ln" name="line" value="{{.Line}}"{{if .Selected}} aria-current="true"{{end}}>{{if .Breakpoint}}<span aria-label="{{T "inspectmap.breakpoint" "Breakpoint"}}" title="{{T "inspectmap.breakpoint" "Breakpoint"}}">● </span>{{end}}{{.Line}}</button><pre>{{.Text}}</pre></div>{{end}}
{{if .Next}}<button class="link" type="submit" name="line" value="{{.Next}}">{{T "inspectpage.next" "Next"}}</button>{{end}}</form>
{{else}}<p class="note">{{if $.JS}}{{T "inspectpage.no_scripts" "No scripts captured for this page."}}{{else}}{{T "inspectpage.js_off" "JavaScript is off for this site"}}{{end}}</p>{{end}}
{{else}}{{if not .Busy}}<p class="note">{{T "common.loading" "Loading…"}}</p>{{end}}{{end}}
</section>{{end}}`
