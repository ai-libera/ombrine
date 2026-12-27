package engine

import (
	"encoding/base64"
	"net/url"
	"strings"
)

// Only the inspector retains mappings. A generated script's execution
// name, exact source and script goal determine its key. Neither the file
// field in a map nor its display names can select the debugger target.
type inspectSourceMaps map[[32]byte]inspectMapEntry

type inspectMapEntry struct {
	decoded *inspectSourceMap
	ref     string // display only, never a request target
	issue   inspectMapIssue
	manual  bool
}

func (maps inspectSourceMaps) budget(except [32]byte) inspectMapBudget {
	b := fullInspectMapBudget()
	for id, entry := range maps {
		if m := entry.decoded; id != except && m != nil {
			b.bytes -= m.bytes
			b.files -= len(m.files)
			b.segments -= len(m.points)
		}
	}
	return b
}

// A compatible reload can preserve manual maps. If we need the space,
// retire entries that no longer describe any script in this snapshot.
func (st *inspectDoc) reclaimMaps() bool {
	n := len(st.maps)
	for id := range st.maps {
		if st.scriptIndex(id) == 0 {
			delete(st.maps, id)
		}
	}
	return n != len(st.maps)
}

func (st *inspectDoc) decodeSourceMap(data []byte, src inspectSource) (*inspectSourceMap, inspectMapIssue) {
	m, issue := decodeInspectMap(data, src.Text, st.maps.budget(src.SourceID))
	if issue == inspectMapFull && st.reclaimMaps() {
		return decodeInspectMap(data, src.Text, st.maps.budget(src.SourceID))
	}
	return m, issue
}

// Only retry an over-budget inline map after an explicit edit frees space.
func (maps inspectSourceMaps) retryFull() {
	for id, entry := range maps {
		if entry.issue == inspectMapFull {
			delete(maps, id)
		}
	}
}

// Recognize a trailing map directive. External references are inert hints.
// The UI can also attach a map to a script with no directive.
func inspectMapDirective(script string) string {
	script = strings.TrimSpace(script)
	if start := strings.LastIndexAny(script, "\r\n\u2028\u2029"); start >= 0 {
		script = strings.TrimSpace(script[start:])
	}
	switch {
	case strings.HasPrefix(script, "//#"), strings.HasPrefix(script, "//@"):
		script = script[3:]
	case strings.HasPrefix(script, "/*#") && strings.HasSuffix(script, "*/"):
		script = script[3 : len(script)-2]
	default:
		return ""
	}
	ref, ok := strings.CutPrefix(strings.TrimSpace(script), "sourceMappingURL=")
	if !ok {
		return ""
	}
	return strings.TrimSpace(ref)
}

func inspectInlineMap(ref string) ([]byte, bool) {
	meta, payload, ok := strings.Cut(ref, ",")
	if !ok || len(meta) > 80 || len(payload) > inspectSourceBytes {
		return nil, false
	}
	meta = strings.ToLower(meta)
	meta, encoded := strings.CutSuffix(meta, ";base64")
	switch meta {
	case "data:application/json", "data:application/json;charset=utf-8", "data:application/json;charset=utf8":
	default:
		return nil, false
	}
	// PathUnescape preserves '+' in base64 and in the original content.
	payload, err := url.PathUnescape(payload)
	if err != nil {
		return nil, false
	}
	if !encoded {
		return []byte(payload), true
	}
	codec := base64.StdEncoding
	if len(payload)%4 != 0 {
		codec = base64.RawStdEncoding
	}
	data, err := codec.DecodeString(payload)
	return data, err == nil
}

// Cache unsuccessful discovery too. Rebuilding the panel for a console
// badge update must not keep decoding a malformed inline map.
func (st *inspectDoc) sourceMap(src inspectSource) inspectMapEntry {
	id := src.SourceID
	if id == ([32]byte{}) {
		return inspectMapEntry{}
	}
	if e, ok := st.maps[id]; ok {
		return e
	}
	if st.maps == nil {
		st.maps = make(inspectSourceMaps)
	}
	if len(st.maps) >= inspectSourceCount {
		st.reclaimMaps()
	}
	var e inspectMapEntry
	ref := inspectMapDirective(src.Text)
	if len(ref) >= 5 && strings.EqualFold(ref[:5], "data:") {
		if data, ok := inspectInlineMap(ref); ok {
			e.decoded, e.issue = st.decodeSourceMap(data, src)
		} else {
			e.issue = inspectMapInvalid
		}
	} else {
		e.ref = strings.Clone(agentClean(ref, 256))
	}
	st.maps[id] = e
	return e
}

func (st *inspectDoc) scriptIndex(id [32]byte) int {
	if id != ([32]byte{}) {
		for i, src := range st.snap.Sources {
			if src.SourceID == id {
				return i + 1
			}
		}
	}
	return 0
}

// Generated IDs are one-based positions in the capture. Reserve the rest
// of their range before assigning IDs to originals so appended scripts
// cannot change the active selection or a search hit.
func inspectOriginalID(script, file int) int {
	return inspectSourceCount + (script-1)*inspectMapFiles + file + 1
}

// Show the generated script number beside an authored name. Two
// different bundles can both contain an identically named "index.ts".
func inspectOriginalScript(id int) int {
	if id <= inspectSourceCount {
		return 0
	}
	script, _ := splitInspectSourceID(id)
	return script
}

func splitInspectSourceID(id int) (script, file int) {
	if id <= inspectSourceCount {
		return id, -1
	}
	i := id - inspectSourceCount - 1
	return i/inspectMapFiles + 1, i % inspectMapFiles
}

func (st *inspectDoc) sourceCatalog() ([]inspectSource, []int) {
	scripts := st.snap.Sources
	sources := append([]inspectSource(nil), scripts...)
	ids := make([]int, len(scripts))
	for i := range scripts {
		ids[i] = i + 1
	}
	for i, src := range scripts {
		m := st.sourceMap(src).decoded
		if m == nil || st.scriptIndex(src.SourceID) != i+1 {
			continue // identical generated scripts share original files
		}
		for file, f := range m.files {
			if f.Name != "" {
				sources = append(sources, f)
				ids = append(ids, inspectOriginalID(i+1, file))
			}
		}
	}
	return sources, ids
}

// A return value of line=0 denotes an original line with no mapping.
// Never silently arm the same line number in the generated script.
func (st *inspectDoc) generatedSource(id, line, column int) (int, int, int) {
	script, file := splitInspectSourceID(id)
	if script < 1 || script > len(st.snap.Sources) {
		return 0, 0, 0
	}
	if file < 0 {
		if s := &st.source; s.pretty != nil && s.id == id {
			line, column = s.pretty.generated(line, column)
		}
		return script, line, column
	}
	if m := st.maps[st.snap.Sources[script-1].SourceID].decoded; m != nil {
		if ref, ok := m.originalLine(file, line); ok {
			s := st.source
			if id == s.id && line == s.line && s.mappedLine != 0 {
				return script, s.mappedLine, s.mappedColumn
			}
			p := m.points[ref.first]
			return script, p.line, p.column
		}
	}
	return script, 0, 0
}

// Mark every visible original line covered by a breakpoint, including
// multiple statements on one generated line and split original lines.
func (st *inspectDoc) markSourcePoints(rows []inspectSourceLine) {
	script, file := splitInspectSourceID(rows[0].ID)
	id := st.snap.Sources[script-1].SourceID
	if file < 0 {
		for i := range rows {
			_, line, _ := st.generatedSource(script, rows[i].Line, rows[i].Column)
			rows[i].Breakpoint = st.hasPoint(id, line)
		}
		return
	}
	if m := st.maps[id].decoded; m != nil {
		for _, point := range st.points {
			if point.SourceID != id {
				continue
			}
			for _, p := range m.generatedLine(point.Line) {
				if i := p.srcLine - rows[0].Line; p.file == file && i >= 0 && i < len(rows) {
					rows[i].Breakpoint = true
				}
			}
		}
	}
}

func (st *inspectDoc) authoredLocation(id [32]byte, line, column int) (inspectSourceLine, bool) {
	script := st.scriptIndex(id)
	if script == 0 {
		return inspectSourceLine{}, false
	}
	m := st.sourceMap(st.snap.Sources[script-1]).decoded
	if m == nil {
		return inspectSourceLine{}, false
	}
	p, ok := m.original(line, column)
	if !ok {
		return inspectSourceLine{}, false
	}
	ref, ok := m.originalLine(p.file, p.srcLine)
	if !ok {
		return inspectSourceLine{}, false
	}
	f := m.files[p.file]
	text := f.Text[ref.start:ref.end]
	return inspectSourceLine{
		ID: inspectOriginalID(script, p.file), Name: agentClean(f.Name, 256),
		Line: p.srcLine, Column: p.srcColumn,
		Text: inspectSourceSnippet(text, utf16ToByte(text, p.srcColumn-1), 1024),
	}, true
}

func (st *inspectDoc) openSource(id [32]byte, line, column int) bool {
	script := st.scriptIndex(id)
	if script == 0 || line < 1 {
		return false
	}
	if loc, ok := st.authoredLocation(id, line, column); ok {
		st.selectOriginal(loc, line, column)
	} else if s := &st.source; script == s.id && (s.pretty != nil || s.mapEditing) {
		// Returning through Open in Sources can move the selection in
		// this same script without abandoning its editor or formatting.
		if s.pretty != nil {
			line, column = s.pretty.display(line, column)
		}
		s.line, s.column, s.searching, s.view = line, column, false, nil
	} else {
		st.source = inspectSourceState{id: script, line: line, column: column, query: st.source.query}
	}
	return true
}

func (st *inspectDoc) selectOriginal(loc inspectSourceLine, line, column int) {
	st.source = inspectSourceState{
		id: loc.ID, line: loc.Line, column: loc.Column, query: st.source.query,
		mappedLine: line, mappedColumn: column,
	}
}
