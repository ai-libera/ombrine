package engine

import (
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Map data stays with the trusted inspector and never enters history.
// The map editor is an explicit action, independent of source selection.
type inspectMapPanel struct {
	Original, Attached, Manual, Editing bool
	CanMap, Invalid, Full               bool
	Split, Shared                       bool
	Pretty, PrettyFailed                bool
	Reference, GeneratedName            string
	Draft                               string
	GeneratedLine                       int
}

// Keep one bounded draft when a panel switch removes its textarea.
// The document and script ids also key the live control. Never put this
// text in the map cache, which can survive a compatible browser reload.
func (st *inspectDoc) saveMapInput(ds *docState) {
	s := &st.source
	if !s.mapEditing || !st.snap.currentDocument() {
		return
	}
	id := "map-" + strconv.FormatUint(st.document, 10) + "-" + strconv.Itoa(s.id)
	n := ds.doc.GetElementByID(id)
	if n == nil || !n.IsHTMLElement("textarea") {
		return
	}
	s.saveMapDraft(n.Value())
}

func (s *inspectSourceState) saveMapDraft(text string) {
	s.mapDraft = ""
	switch {
	case len(text) > inspectMapBytes:
		s.mapIssue = inspectMapFull
	case !utf8.ValidString(text) || strings.IndexByte(text, 0) >= 0:
		s.mapIssue = inspectMapInvalid
	default:
		s.mapDraft = strings.Clone(text)
	}
}

func (st *inspectDoc) sourceMapPanel(id, line int) inspectMapPanel {
	script, file := splitInspectSourceID(id)
	if script < 1 || script > len(st.snap.Sources) {
		return inspectMapPanel{}
	}
	src := st.snap.Sources[script-1]
	entry := st.maps[src.SourceID]
	issue := entry.issue
	if st.source.mapIssue != inspectMapOK {
		issue = st.source.mapIssue
	}
	v := inspectMapPanel{
		Original: file >= 0, CanMap: src.SourceID != ([32]byte{}),
		Attached: entry.decoded != nil, Manual: entry.manual,
		Editing: st.source.mapEditing, Invalid: issue == inspectMapInvalid, Full: issue == inspectMapFull,
		Reference: entry.ref, GeneratedName: agentClean(src.Name, 256), Draft: st.source.mapDraft,
		Pretty: st.source.pretty != nil, PrettyFailed: st.source.prettyFailed,
	}
	_, v.GeneratedLine, _ = st.generatedSource(id, line, st.source.column)
	if !v.Original {
		v.Shared = v.Pretty && st.source.pretty.shared(line)
	} else if m := entry.decoded; m != nil {
		if ref, ok := m.originalLine(file, line); ok {
			first := m.points[ref.first]
			first.line = v.GeneratedLine
			v.Split, v.Shared = ref.split && st.source.mappedLine == 0, m.sharedLine(first)
		}
	}
	return v
}

// Prefer the corresponding original line. A generated prologue may not
// have one, in which case open the first embedded source at its beginning.
func (st *inspectDoc) showOriginal(src inspectSource, m *inspectSourceMap) {
	s := &st.source
	_, line, column := st.generatedSource(s.id, s.line, s.column)
	if loc, ok := st.authoredLocation(src.SourceID, line, column); ok {
		st.selectOriginal(loc, line, column)
		return
	}
	for i, f := range m.files {
		if f.Name != "" {
			*s = inspectSourceState{id: inspectOriginalID(st.scriptIndex(src.SourceID), i), line: 1, query: s.query}
			return
		}
	}
}

func (st *inspectDoc) sourceMapAction(q url.Values) {
	s := &st.source
	if q.Get("document") != strconv.FormatUint(st.document, 10) || q.Get("script") != strconv.Itoa(s.id) {
		return
	}
	script, line, column := st.generatedSource(s.id, s.line, s.column)
	if script == 0 {
		return
	}
	src := st.snap.Sources[script-1]
	if src.SourceID == ([32]byte{}) {
		return
	}
	entry := st.sourceMap(src)
	cmd := lastValue(q["mapCommand"])
	if script != s.id {
		if cmd == "generated" {
			*s = inspectSourceState{id: script, line: max(line, 1), column: column, query: s.query}
		}
		return
	}
	switch cmd {
	case "pretty":
		if s.pretty == nil && !s.mapEditing && !s.prettyFailed {
			if v := inspectPrettySource(src.Text); v != nil {
				line, column = v.display(line, column)
				*s = inspectSourceState{id: script, line: line, column: column, query: s.query, pretty: v}
			} else {
				s.prettyFailed = true
			}
		}
	case "raw":
		if s.pretty != nil && !s.mapEditing {
			*s = inspectSourceState{id: script, line: line, column: column, query: s.query}
		}
	case "edit":
		s.mapEditing = true
	case "cancel":
		s.mapEditing, s.mapIssue, s.mapDraft = false, inspectMapOK, ""
	case "apply":
		if !s.mapEditing {
			return
		}
		input := lastValue(q["mapJSON"])
		// Form submission expands textarea newlines to CRLF. Count the
		// same bytes the developer entered and the saved draft retained.
		if len(input) > inspectMapBytes && len(input) <= 2*inspectMapBytes {
			input = strings.ReplaceAll(input, "\r\n", "\n")
		}
		if len(input) > inspectMapBytes {
			s.mapIssue = inspectMapFull
			return
		}
		decoded, issue := st.decodeSourceMap([]byte(input), src)
		if issue != inspectMapOK {
			s.mapIssue = issue
			return
		}
		st.maps[src.SourceID] = inspectMapEntry{decoded: decoded, manual: true}
		st.maps.retryFull()
		st.showOriginal(src, decoded)
	case "remove":
		if entry.manual {
			delete(st.maps, src.SourceID) // restore any embedded map
			st.maps.retryFull()
		}
	case "original":
		if entry.decoded != nil {
			st.showOriginal(src, entry.decoded)
		}
	}
}

const inspectMapHTML = `
{{if .CanMap}}
<form class="inline" method="post" action="about:inspect"><input type="hidden" name="op" value="srcmap">
<input type="hidden" name="document" value="{{$.Document}}"><input type="hidden" name="script" value="{{.ID}}">
<div class="bar" style="overflow-wrap:anywhere">
{{if .Original}}
<button type="submit" name="mapCommand" value="generated">{{T "inspectmap.generated" "Generated source"}}</button>
<span class="note">{{.GeneratedName}}{{if .GeneratedLine}} · {{T "inspectmap.line" "Line {n}" "n" .GeneratedLine}}{{end}}</span>
{{if not .GeneratedLine}}<span class="note">{{T "inspectmap.unmapped" "No generated code is mapped to this line."}}</span>{{end}}
{{if .Split}}<span class="note">{{T "inspectmap.split" "Using the first of several generated lines."}}</span>{{end}}
{{if .Shared}}<span class="note">{{T "inspectmap.shared" "Several original lines share this breakpoint. Execution can stop on another statement."}}</span>{{end}}
{{else if .Editing}}
<label for="map-{{$.Document}}-{{.ID}}">{{T "inspectmap.input" "Paste a version 3 JSON source map with sourcesContent, up to 512 KiB. No URLs are loaded."}}</label>
<textarea id="map-{{$.Document}}-{{.ID}}" name="mapJSON" data-filter rows="3" maxlength="524288" autocomplete="off" spellcheck="false">
{{.Draft}}</textarea>
<button type="submit" name="mapCommand" value="apply">{{T "inspectmap.apply" "Apply source map"}}</button>
<button type="submit" name="mapCommand" value="cancel">{{T "inspectmap.cancel" "Cancel"}}</button>
{{else}}
{{if .Pretty}}
<button type="submit" name="mapCommand" value="raw">{{T "inspectmap.raw" "Show unformatted"}}</button>
<span class="note">{{T "inspectmap.generated" "Generated source"}} · {{T "inspectmap.line" "Line {n}" "n" .GeneratedLine}}</span>
{{if .Shared}}<span class="note">{{T "inspectmap.pretty_shared" "Breakpoints apply to the entire generated line, including other formatted lines."}}</span>{{end}}
{{else if .PrettyFailed}}<span class="note">{{T "inspectmap.pretty_failed" "Formatting unavailable for this script. Showing the unmodified source."}}</span>
{{else}}<button type="submit" name="mapCommand" value="pretty">{{T "inspectmap.pretty" "Pretty-print"}}</button>{{end}}
{{if .Attached}}<button type="submit" name="mapCommand" value="original">{{T "inspectmap.original" "Original source"}}</button>{{end}}
<button class="link" type="submit" name="mapCommand" value="edit">{{if .Attached}}{{T "inspectmap.replace" "Replace source map"}}{{else}}{{T "inspectmap.attach" "Add source map"}}{{end}}</button>
{{if .Manual}}<button class="link" type="submit" name="mapCommand" value="remove">{{T "inspectmap.remove" "Remove pasted map"}}</button>{{end}}
{{if .Reference}}<span class="note">{{T "inspectmap.reference" "Map reference"}} · {{.Reference}}</span>{{end}}
{{end}}
{{if .Invalid}}<span class="warn">{{T "inspectmap.invalid" "Cannot read this map. Check the generated script and embedded sources."}}</span>{{end}}
{{if .Full}}<span class="warn">{{T "inspectmap.full" "Source map limit reached. Try a smaller map or remove a pasted map."}}</span>{{end}}
</div></form>
{{end}}`
