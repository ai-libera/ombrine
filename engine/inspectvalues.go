package engine

import (
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"weak"

	"browser/dom"
	"browser/js"
)

// Keep a draft across panel changes and pauses. The only possible
// source is the developer's own input in this inspector document.
// Never restore a truncated command or rewrite any of its characters.
func (st *inspectDoc) saveConsoleInput(ds *docState) {
	n := ds.doc.GetElementByID("src")
	if n == nil || !n.IsHTMLElement("input") || n.GetAttr("data-document") != strconv.FormatUint(st.document, 10) {
		return
	}
	st.command = ""
	if src := n.Value(); len(src) <= inspectSrcMax && inspectText(src, 0) == src && !strings.Contains(src, "\n") {
		st.command = src
	}
}

// Inspecting the result of a deliberate Console evaluation must not call
// page-supplied toJSON, getters or then. Automation has a separate JSON
// serialization contract. Observe real promises with an internal reaction.
func inspectEvalValue(rt *js.Runtime, v js.Value, maxBytes int, send func(agentEvalResult)) {
	finish := func(fulfilled bool, value js.Value) {
		var result agentEvalResult
		if o := value.Object(); o == nil {
			result.s = (&agentSer{rt: rt, max: maxBytes}).top(value)
		} else if o.Brand() == js.BrandError || o.Brand() == js.BrandDate || o.Brand() == js.BrandRegExp {
			result.s = agentCutBytes(js.InspectLimit(rt, value, maxBytes), maxBytes)
		} else if n, ok := o.Host().(*dom.Node); ok && n != nil && n.Type == dom.ElementNode {
			result.s = "<" + inspectLabel(n) + ">"
		} else {
			result.values = rt.DebugPreviews([]js.Value{value})
			result.s = agentBrandName(o.Brand())
			if len(result.values) != 0 {
				result.s = inspectObjectSummary(result.values[0], o.Brand())
			}
		}
		if !fulfilled {
			result.err = errors.New("Uncaught (in promise) " + result.s)
		}
		send(result)
	}
	if !rt.DebugObservePromise(v.Object(), finish) {
		finish(true, v)
	}
}

// Keep a compact first level for scanning and filtering the Console.
// Only the already captured data is read, including for sparse arrays.
func inspectObjectSummary(p js.DebugPreview, brand js.Brand) string {
	if len(p.Children) == 0 {
		switch brand {
		case js.BrandMap, js.BrandSet, js.BrandWeakMap, js.BrandWeakSet, js.BrandArrayBuffer, js.BrandTypedArray, js.BrandDataView:
			return agentBrandName(brand)
		}
		return p.Value
	}
	var fields []string
	for _, prop := range p.Children[:min(len(p.Children), 5)] {
		fields = append(fields, strconv.Quote(prop.Name)+": "+prop.Value)
	}
	if len(p.Children) > 5 || strings.HasSuffix(p.Value, "…") {
		fields = append(fields, "…")
	}
	return "{" + strings.Join(fields, ", ") + "}"
}

// InspectConsoleDetails is an immutable UI-only addition to a log line.
// A weak identity ties it to a particular top-level document. It never
// holds a page, interpreter object, property handle or callback alive.
type InspectConsoleDetails struct {
	doc    weak.Pointer[docState]
	values []js.DebugPreview
	caller js.DebugLocation
}

// captureConsole runs synchronously on the target loop, after the
// per-window and per-page log limits. An ordinary observer gets only text.
func (p *Page) captureConsole(o AgentObserver, ds *docState, level, msg string, args []js.Value) bool {
	rec, ok := o.(interface {
		InspectConsole(*Page, string, string, *InspectConsoleDetails)
	})
	if !ok || p.cfg.Inspect == nil || ds == nil || ds.parent != nil || ds != p.cur || ds.unloaded ||
		!ds.scripting || agentInternal(ds) {
		return false
	}
	rt := scriptRuntime(ds)
	if rt == nil {
		return false
	}
	values, caller := rt.DebugPreviews(args), rt.DebugCaller()
	if len(values) == 0 && caller.Line == 0 {
		return false
	}
	rec.InspectConsole(p, level, msg, &InspectConsoleDetails{doc: weak.Make(ds), values: values, caller: caller})
	return true
}

// Only expanded rows are rendered. Keys are made from an entry or pause
// number and numeric child indices. Neither property names nor values
// ever serve as command parameters.
type inspectValueState struct {
	open    []string
	buttons map[string]bool
	links   map[string]js.DebugLocation
	rows    int
}

type inspectValueRow struct {
	Name, Value, Key string
	Depth            int
	Open             bool
}

type inspectBindingRow struct {
	K, V    string
	Preview []inspectValueRow
}

func (v *inspectValueState) begin() {
	v.buttons = nil
	v.links = nil
	v.rows = 0
}

func (v *inspectValueState) tree(key string, roots []js.DebugPreview, log bool) []inspectValueRow {
	var out []inspectValueRow
	var add func(string, js.DebugPreview, int)
	add = func(key string, p js.DebugPreview, depth int) {
		if v.rows >= 384 || depth > 3 {
			return
		}
		v.rows++
		row := inspectValueRow{Name: inspectText(p.Name, 128), Value: inspectText(p.Value, 128), Depth: depth}
		if depth == 0 {
			row.Name = ""
			if log && len(roots) > 1 {
				row.Name = "[" + inspectText(p.Name, 8) + "]"
			}
		}
		if len(p.Children) != 0 && depth < 3 {
			if v.buttons == nil {
				v.buttons = make(map[string]bool)
			}
			v.buttons[key] = true
			row.Key, row.Open = key, slices.Contains(v.open, key)
		}
		out = append(out, row)
		if row.Open {
			for j, child := range p.Children {
				add(key+"."+strconv.Itoa(j), child, depth+1)
			}
		}
	}
	for i, root := range roots {
		if len(root.Children) > 0 {
			add(key+"."+strconv.Itoa(i), root, 0)
		}
	}
	return out
}

func (st *inspectDoc) valueAction(q url.Values) {
	view := inspectViewName(q)
	if view != "console" && (view != "debug" || st.pause == nil || !st.validFrame(q)) {
		return
	}
	v := &st.values
	if key := q.Get("toggle"); v.buttons[key] {
		if slices.Contains(v.open, key) {
			v.open = slices.DeleteFunc(v.open, func(k string) bool { return k == key || strings.HasPrefix(k, key+".") })
		} else {
			if len(v.open) >= 32 {
				v.open = v.open[1:]
			}
			v.open = append(v.open, key)
		}
		return
	}
	if loc, ok := v.links[q.Get("entry")]; ok && view == "console" && st.openSource(loc.SourceID, loc.Line, loc.Column) {
		q.Set("view", "sources")
	}
}

func (st *inspectDoc) consoleDetails(row *inspectRow, details *InspectConsoleDetails) {
	if details == nil || !st.snap.currentDocument() || st.snap.page.running.Load() != details.doc.Value() {
		return
	}
	row.Values = st.values.tree(row.ID, details.values, true)
	loc := details.caller
	script := st.scriptIndex(loc.SourceID)
	if loc.Line < 1 || script == 0 {
		return
	}
	name, line, col := st.snap.Sources[script-1].Name, loc.Line, loc.Column
	if pos, ok := st.authoredLocation(loc.SourceID, loc.Line, loc.Column); ok {
		name, line, col = pos.Name, pos.Line, pos.Column
	}
	if st.values.links == nil {
		st.values.links = make(map[string]js.DebugLocation)
	}
	st.values.links[row.ID] = loc
	row.Location = inspectText(name, 256) + " · " + strconv.Itoa(line) + ":" + strconv.Itoa(col)
}

func (st *inspectDoc) bindingObject(name string) []js.DebugPreview {
	if st.pause != nil && st.frame >= 0 && st.frame < len(st.pause.Frames) {
		for _, p := range st.pause.Frames[st.frame].Previews {
			if p.Name == name && len(p.Children) != 0 {
				return []js.DebugPreview{p}
			}
		}
	}
	return nil
}

func (st *inspectDoc) bindingRow(key, name, value string) inspectBindingRow {
	row := inspectBindingRow{K: inspectText(name, 128), V: inspectText(value, 1024)}
	id := "d" + strconv.FormatUint(st.pauseID, 10) + "." + strconv.Itoa(st.frame) + "." + key
	row.Preview = st.values.tree(id, st.bindingObject(name), false)
	return row
}

// The same scriptless controls render frozen object trees on three
// surfaces. A separate form prevents expansion from submitting a Watch
// change or a Console input.
const inspectValueRowsHTML = `
{{range .}}<div class="pv p{{.Depth}}">{{if .Key}}<button type="submit" class="link" name="toggle" value="{{.Key}}" aria-expanded="{{if .Open}}true{{else}}false{{end}}">{{if .Open}}▾{{else}}▸{{end}} {{if .Name}}<bdi>{{.Name}}</bdi> · {{end}}<bdi>{{.Value}}</bdi></button>{{else}}{{if .Name}}<bdi>{{.Name}}</bdi> · {{end}}<bdi>{{.Value}}</bdi>{{end}}</div>{{end}}`

const inspectConsoleDetailsHTML = `
{{if or .Values .Location}}<form class="pv-tree" method="post" action="about:inspect"><input type="hidden" name="op" value="objects">
<input type="hidden" name="document" value="{{$.Document}}">{{if $.Paused}}<input type="hidden" name="pause" value="{{$.PauseID}}">{{end}}
{{if .Location}}<button type="submit" name="entry" value="{{.ID}}" class="link pv-source" title="{{T "inspectpage.open_source" "Open in Sources"}}">{{.Location}}</button>{{end}}
{{with .Values}}` + inspectValueRowsHTML + `{{end}}</form>{{end}}`

const inspectBindingHTML = `
{{with .Preview}}<form class="pv-tree" method="post" action="about:inspect"><input type="hidden" name="op" value="objects">
<input type="hidden" name="document" value="{{$.Document}}"><input type="hidden" name="pause" value="{{$.PauseID}}">
<input type="hidden" name="frame" value="{{$.Frame}}">` + inspectValueRowsHTML + `</form>{{end}}`

const inspectValueCSS = `
.e .message{flex:1;min-width:0}
form.pv-tree{margin:1px 0;max-width:100%;font:12px/1.5 monospace;overflow-wrap:anywhere}
.pv-tree button.link{font:inherit;text-align:left;overflow-wrap:anywhere;white-space:normal;max-width:100%;padding:0 2px}
.pv-tree .pv-source{font-size:11px}
.pv{white-space:pre-wrap;overflow-wrap:anywhere}
.pv.p1{padding-left:1.6em}
.pv.p2{padding-left:3.2em}
.pv.p3{padding-left:4.8em}
.pv .link[aria-expanded=true]{font-weight:bold}
.pv bdi{unicode-bidi:isolate}
`
