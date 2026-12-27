package engine

import (
	"cmp"
	"encoding/json"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

// Source maps are view data on the inspector's loop. A map never supplies
// a script identity, executable code, a URL to fetch or a file to open.
// Support ordinary v3 maps with embedded source text (ECMA-426).
const (
	inspectMapBytes    = 512 << 10 // one JSON input
	inspectMapTotal    = 1 << 20   // retained original source names and text per inspector
	inspectMapFiles    = 128       // source slots across all maps
	inspectMapSegments = 32768     // bounds both location indices across all maps
)

type inspectMapIssue uint8

const (
	inspectMapOK inspectMapIssue = iota
	inspectMapInvalid
	inspectMapFull
)

type inspectMapBudget struct{ bytes, files, segments int }

func fullInspectMapBudget() inspectMapBudget {
	return inspectMapBudget{inspectMapTotal, inspectMapFiles, inspectMapSegments}
}

type inspectSourceMap struct {
	files  []inspectSource   // Name is empty for entries with no embedded content
	points []inspectMapPoint // ordered by generated line and column
	lines  []inspectMapLine  // ordered by original file and line
	bytes  int
}

// Use one-based lines and UTF-16 columns throughout, like the interpreter.
// A one-field segment starts an unmapped range and has file = -1.
type inspectMapPoint struct {
	line, column             int
	file, srcLine, srcColumn int
}

type inspectMapLine struct {
	first      int // index of earliest generated location
	start, end int // byte slice of the original line
	split      bool
}

type inspectMapJSON struct {
	Version        int
	SourceRoot     string
	Sources        []string
	SourcesContent []*string
	Names          []string
	Mappings       string
	Sections       json.RawMessage
}

// Bound the decoder's transient slices and nesting, including extension
// fields we won't keep. encoding/json validates the actual JSON grammar.
func inspectMapShape(data []byte) bool {
	depth, entries := 0, 0
	quoted := false
	for i := 0; i < len(data); i++ {
		b := data[i]
		if quoted {
			switch b {
			case '\\':
				i++
			case '"':
				quoted = false
			}
			continue
		}
		switch b {
		case '"':
			quoted = true
		case '[', '{':
			depth++
			if depth > 16 {
				return false
			}
		case ']', '}':
			depth--
		case ',':
			entries++
			if entries > 16384 {
				return false
			}
		}
	}
	return true
}

func decodeInspectMap(data []byte, generated string, budget inspectMapBudget) (*inspectSourceMap, inspectMapIssue) {
	if len(data) > inspectMapBytes || len(generated) > inspectSourceBytes {
		return nil, inspectMapFull
	}
	var raw inspectMapJSON
	if !utf8.Valid(data) || !inspectMapShape(data) || json.Unmarshal(data, &raw) != nil ||
		raw.Version != 3 || raw.Sections != nil || len(raw.Sources) == 0 ||
		len(raw.SourcesContent) != len(raw.Sources) || raw.Mappings == "" {
		return nil, inspectMapInvalid
	}
	if len(raw.Sources) > budget.files {
		return nil, inspectMapFull
	}
	m := &inspectSourceMap{files: make([]inspectSource, len(raw.Sources))}
	root := agentClean(raw.SourceRoot, 256)
	for i, content := range raw.SourcesContent {
		if content == nil {
			continue // never look up missing sources
		}
		name := agentClean(raw.Sources[i], 256)
		if name == "" {
			continue
		}
		if root != "" {
			name = strings.TrimSuffix(root, "/") + "/" + strings.TrimPrefix(name, "/")
		}
		m.bytes += len(name) + len(*content)
		if m.bytes > budget.bytes {
			return nil, inspectMapFull
		}
		m.files[i] = inspectSource{Name: name, Text: *content, Size: len(*content)}
	}
	// Count nonempty segments before allocating either index. Empty
	// generated lines do not need entries, even in a very sparse map.
	n := 0
	for i, b := range raw.Mappings {
		if b != ',' && b != ';' && (i == 0 || raw.Mappings[i-1] == ',' || raw.Mappings[i-1] == ';') {
			n++
		}
	}
	if n > budget.segments {
		return nil, inspectMapFull
	}
	m.points = make([]inspectMapPoint, 0, n)
	if !m.decodePoints(raw.Mappings, len(raw.Names), generated) || !m.indexLines() {
		return nil, inspectMapInvalid
	}
	return m, inspectMapOK
}

const inspectMapDigits = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"

// Five 5-bit groups suffice for any signed delta in our bounded sources.
// Reject overlong values and the sign-only encoding for -2^31.
func inspectMapVLQ(s string) (int, string, bool) {
	v := 0
	for shift := 0; shift < 25 && s != ""; shift += 5 {
		d := strings.IndexByte(inspectMapDigits, s[0])
		if d < 0 {
			break
		}
		s = s[1:]
		v |= (d & 31) << shift
		if d < 32 {
			if v&1 != 0 {
				return -(v >> 1), s, v != 1
			}
			return v >> 1, s, true
		}
	}
	return 0, "", false
}

// The first field is relative to the generated line. All other delta
// accumulators persist across line boundaries, including the optional name.
func (m *inspectSourceMap) decodePoints(encoded string, names int, generated string) bool {
	file, srcLine, srcColumn, name := 0, 1, 1, 0
	for line, text := range inspectSourceLines(generated) {
		if encoded == "" {
			break
		}
		var row string
		row, encoded, _ = strings.Cut(encoded, ";")
		if row == "" {
			continue
		}
		column, maxCol := 1, byteToUTF16(text, len(text))+1
		first := len(m.points)
		for segment := range strings.SplitSeq(row, ",") {
			var values [5]int
			count := 0
			for segment != "" {
				var ok bool
				if count == len(values) {
					return false
				}
				values[count], segment, ok = inspectMapVLQ(segment)
				if !ok {
					return false
				}
				count++
			}
			column += values[0]
			if column < 1 || column > maxCol {
				return false
			}
			point := inspectMapPoint{line: line, column: column, file: -1}
			switch count {
			case 1: // no mapping
			case 4, 5:
				file, srcLine, srcColumn = file+values[1], srcLine+values[2], srcColumn+values[3]
				if file < 0 || file >= len(m.files) || srcLine < 1 || srcLine > inspectMapBytes+1 ||
					srcColumn < 1 || srcColumn > inspectMapBytes+1 {
					return false
				}
				if count == 5 {
					name += values[4]
					if name < 0 || name >= names {
						return false
					}
				}
				point.file, point.srcLine, point.srcColumn = file, srcLine, srcColumn
			default:
				return false
			}
			m.points = append(m.points, point)
		}
		// Relative columns can go backwards. Keep equal-position entries
		// in declaration order.
		slices.SortStableFunc(m.points[first:], func(a, b inspectMapPoint) int {
			return cmp.Compare(a.column, b.column)
		})
	}
	return strings.Trim(encoded, ";") == ""
}

// Index embedded sources in one forward scan per file. Store only lines
// used by a mapping, even if the source is entirely line terminators.
func (m *inspectSourceMap) indexLines() bool {
	order := make([]int, 0, len(m.points))
	for i, p := range m.points {
		if p.file >= 0 && m.files[p.file].Name != "" {
			order = append(order, i)
		}
	}
	slices.SortFunc(order, func(a, b int) int {
		x, y := m.points[a], m.points[b]
		return cmp.Or(cmp.Compare(x.file, y.file), cmp.Compare(x.srcLine, y.srcLine), cmp.Compare(a, b))
	})
	m.lines = make([]inspectMapLine, 0, len(order))
	for file, src := range m.files {
		line := 0
		for start, end := range inspectSourceSpans(src.Text) {
			if len(order) == 0 || m.points[order[0]].file != file {
				break
			}
			line++
			idx := order[0]
			first := m.points[idx]
			if first.srcLine != line {
				continue
			}
			ref := inspectMapLine{first: idx, start: start, end: end}
			maxCol := byteToUTF16(src.Text[start:end], end-start) + 1
			for len(order) > 0 {
				p := m.points[order[0]]
				if p.file != file || p.srcLine != line {
					break
				}
				if p.srcColumn > maxCol {
					return false
				}
				if p.line != first.line {
					ref.split = true
				}
				order = order[1:]
			}
			m.lines = append(m.lines, ref)
		}
		if len(order) > 0 && m.points[order[0]].file == file {
			return false // the map refers past the embedded source
		}
	}
	return len(m.lines) != 0
}

func (m *inspectSourceMap) originalLine(file, line int) (inspectMapLine, bool) {
	i, ok := slices.BinarySearchFunc(m.lines, line, func(ref inspectMapLine, line int) int {
		p := m.points[ref.first]
		return cmp.Or(cmp.Compare(p.file, file), cmp.Compare(p.srcLine, line))
	})
	if !ok {
		return inspectMapLine{}, false
	}
	return m.lines[i], true
}

// A column of zero denotes a line selected by the user. For an actual
// interpreter position choose the last segment at or before that column,
// without carrying a mapping across a line break or unmapped segment.
func (m *inspectSourceMap) original(line, column int) (inspectMapPoint, bool) {
	i := sort.Search(len(m.points), func(i int) bool {
		p := m.points[i]
		return p.line > line || p.line == line && p.column > column
	})
	if column > 0 {
		i--
	} else {
		for i < len(m.points) && m.points[i].line == line && !m.available(m.points[i]) {
			i++
		}
	}
	if i < 0 || i >= len(m.points) || m.points[i].line != line || !m.available(m.points[i]) {
		return inspectMapPoint{}, false
	}
	return m.points[i], true
}

func (m *inspectSourceMap) available(p inspectMapPoint) bool {
	return p.file >= 0 && m.files[p.file].Name != ""
}

func (m *inspectSourceMap) generatedLine(line int) []inspectMapPoint {
	i := sort.Search(len(m.points), func(i int) bool { return m.points[i].line >= line })
	j := sort.Search(len(m.points), func(i int) bool { return m.points[i].line > line })
	return m.points[i:j]
}

func (m *inspectSourceMap) sharedLine(first inspectMapPoint) bool {
	for _, p := range m.generatedLine(first.line) {
		if p.file >= 0 && (p.file != first.file || p.srcLine != first.srcLine) {
			return true
		}
	}
	return false
}
