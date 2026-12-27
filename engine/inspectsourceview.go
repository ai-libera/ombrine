package engine

import (
	"iter"
	"strings"
	"unicode/utf8"
)

// Bound the DOM even for a minified bundle or a query matching every line.
// The capture has a separate byte budget. All scans here are on the
// inspector's loop over the immutable snapshot.
const (
	inspectSourcePage       = 64
	inspectSourceContext    = 8
	inspectSourceMatches    = 64
	inspectSourceQueryBytes = 256
)

type inspectSourceData struct {
	ID, Line, Prev, Next, Total int
	Query, Name                 string
	Lines, Matches              []inspectSourceLine
	More, Truncated             bool
}

// The panel translates one-based catalog positions to stable selection IDs.
// Lines and UTF-16 columns are one-based, matching interpreter locations.
type inspectSourceLine struct {
	ID, Line, Column     int
	Name, Text           string
	Selected, Breakpoint bool
}

func (l inspectSourceLine) OriginalScript() int { return inspectOriginalScript(l.ID) }

func inspectSourceQuery(query string) string {
	if len(query) > inspectSourceQueryBytes {
		query = strings.TrimSuffix(truncateUTF8(query, inspectSourceQueryBytes), "…")
	}
	return agentClean(query, 0)
}

func inspectSourceView(sources []inspectSource, id, line int, query string, column int) inspectSourceData {
	d := inspectSourceData{Query: inspectSourceQuery(query)}
	if len(sources) == 0 {
		return d
	}
	if id < 1 || id > len(sources) {
		id = 1
	}
	src := sources[id-1]
	d.ID, d.Name, d.Truncated = id, agentClean(src.Name, 2048), src.Truncated
	// Count without a line index. Even a capture of entirely newlines needs
	// only a window's worth of rows in memory.
	for n := range inspectSourceLines(src.Text) {
		d.Total = n
	}
	d.Line = min(max(line, 1), d.Total)
	first := max(1, d.Line-inspectSourceContext)
	if first > 1 {
		d.Prev = max(1, d.Line-inspectSourcePage)
	}
	if first+inspectSourcePage <= d.Total {
		d.Next = min(d.Total, d.Line+inspectSourcePage)
	}
	needle := strings.ToLower(d.Query)
	for n, text := range inspectSourceLines(src.Text) {
		if n < first {
			continue
		}
		if n >= first+inspectSourcePage {
			break
		}
		at := 0
		if n == d.Line {
			if column > 0 {
				at = utf16ToByte(text, column-1)
			} else if needle != "" {
				at = max(0, inspectSourceMatch(text, needle))
			}
		}
		d.Lines = append(d.Lines, inspectSourceLine{
			ID: id, Line: n, Selected: n == d.Line, Column: byteToUTF16(text, at) + 1,
			Text: inspectSourceSnippet(text, at, 1024),
		})
	}
	if needle == "" {
		return d
	}
	// One hit per matching line, in execution order across all scripts.
	for i, s := range sources {
		name := agentClean(s.Name, 256)
		for n, text := range inspectSourceLines(s.Text) {
			at := inspectSourceMatch(text, needle)
			if at < 0 {
				continue
			}
			if len(d.Matches) == inspectSourceMatches {
				d.More = true
				return d
			}
			d.Matches = append(d.Matches, inspectSourceLine{
				ID: i + 1, Line: n, Column: byteToUTF16(text, at) + 1, Name: name,
				Text: inspectSourceSnippet(text, at, 512), Selected: i+1 == id && n == d.Line,
			})
		}
	}
	return d
}

// Keep the original byte offset when a Unicode case mapping changes width.
func inspectSourceMatch(text, needle string) int {
	lower := strings.ToLower(text)
	at := strings.Index(lower, needle)
	if at <= 0 {
		return at
	}
	return runeToByte(text, utf8.RuneCountInString(lower[:at]))
}

// Keep the requested column visible even on a single-line bundle.
func inspectSourceSnippet(text string, at, limit int) string {
	start := inspectSourceStart(text, at, limit)
	if start == 0 {
		return inspectText(text, limit)
	}
	return "…" + inspectText(text[start:], limit)
}

func inspectSourceStart(text string, at, limit int) int {
	start := max(0, min(len(text)-limit, at-limit/4))
	for start < at && !utf8.RuneStart(text[start]) {
		start++
	}
	return start
}

// Split on JavaScript line terminators, treating CRLF as a single break.
// The final line may be empty.
func inspectSourceLines(text string) iter.Seq2[int, string] {
	return func(yield func(int, string) bool) {
		n := 1
		for start, end := range inspectSourceSpans(text) {
			if !yield(n, text[start:end]) {
				return
			}
			n++
		}
	}
}

func inspectSourceSpans(text string) iter.Seq2[int, int] {
	return func(yield func(int, int) bool) {
		start := 0
		for i, r := range text {
			switch r {
			case '\r', '\n', '\u2028', '\u2029':
				if r == '\n' && i > 0 && text[i-1] == '\r' {
					start = i + 1
					continue
				}
				if !yield(start, i) {
					return
				}
				start = i + utf8.RuneLen(r)
			}
		}
		yield(start, len(text))
	}
}
