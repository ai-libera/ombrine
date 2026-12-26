// Package markdown parses untrusted panel and document text.
package markdown

import (
	"net/url"
	"strconv"
	"strings"
)

// A small Markdown subset for the panel: model output is untrusted text,
// so it is never treated as HTML; it is parsed into styled spans that
// the panel draws itself. Supported: paragraphs, # headings, - / 1.
// lists (nested by indentation), > quotes, ``` code blocks, --- rules,
// **bold**, *italic*, `code` and [text](http(s) URL) links. Everything
// else is plain text. Linear time; bounded output.

// MDKind is a block kind.
type MDKind int

const (
	MDPara MDKind = iota
	MDHeading
	MDBullet
	MDNumbered
	MDQuote
	MDCode
	MDRule
	MDTable
)

// MDSpan is a run of inline text with one style.
type MDSpan struct {
	Text          string
	Bold          bool
	Italic        bool
	Code          bool
	URL           string
	Image, Strike bool
}

// MDBlock is one block.
type MDBlock struct {
	Kind   MDKind
	Level  int // heading level 1-6; list nesting depth 0-3
	Number int // numbered list item number
	Spans  []MDSpan
	Code   string // MDCode content
	Rows   [][]string
	Lang   string
}

const (
	mdMaxInput  = 4 << 20
	MaxBlocks   = 10000
	mdMaxInline = 16 << 10 // longer lines are not inline-parsed
)

// Parser enables document extensions only for the inert document viewer.
type Parser struct {
	Document bool
	Language func(string, int) string
}

func (p Parser) ParseMarkdown(s string) []MDBlock {
	if len(s) > mdMaxInput {
		s = s[:mdMaxInput]
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	lines := strings.Split(s, "\n")
	var out []MDBlock
	var para []string
	flush := func() {
		if len(para) > 0 {
			out = append(out, MDBlock{Kind: MDPara, Spans: p.ParseInline(strings.Join(para, " "))})
			para = para[:0]
		}
	}
	for i := 0; i < len(lines) && len(out) < MaxBlocks; i++ {
		raw := lines[i]
		line := strings.TrimRight(raw, " \t")
		trim := strings.TrimLeft(line, " \t")
		indent := len(line) - len(trim)
		switch {
		case strings.HasPrefix(trim, "```") || strings.HasPrefix(trim, "~~~"):
			flush()
			fence := trim[:3]
			info := strings.TrimSpace(trim[3:])
			lang := info[:min(len(info), 32)]
			if p.Language != nil {
				lang = p.Language(info, 20)
			}
			var code []string
			i++
			for ; i < len(lines); i++ {
				if strings.HasPrefix(strings.TrimLeft(lines[i], " \t"), fence) {
					break
				}
				code = append(code, strings.TrimRight(lines[i], "\r"))
			}
			out = append(out, MDBlock{Kind: MDCode, Code: strings.Join(code, "\n"), Lang: lang})
		case p.Document && i+1 < len(lines) && tableStart(trim, lines[i+1]):
			flush()
			rows := [][]string{cells(trim)}
			i++
			for i+1 < len(lines) && strings.Contains(lines[i+1], "|") {
				i++
				rows = append(rows, cells(lines[i]))
			}
			out = append(out, MDBlock{Kind: MDTable, Rows: rows})
		case p.Document && len(para) > 0 && len(trim) > 0 && (trim[0] == '=' || trim[0] == '-') && strings.Trim(trim, trim[:1]) == "":
			level := 1
			if trim[0] == '-' {
				level = 2
			}
			flush()
			out[len(out)-1].Kind = MDHeading
			out[len(out)-1].Level = level
		case trim == "":
			flush()
		case isRule(trim):
			flush()
			out = append(out, MDBlock{Kind: MDRule})
		case strings.HasPrefix(trim, "#"):
			n := 0
			for n < len(trim) && trim[n] == '#' {
				n++
			}
			if n <= 6 && (n == len(trim) || trim[n] == ' ') {
				flush()
				level := n
				if !p.Document {
					level = min(n, 3)
				}
				out = append(out, MDBlock{Kind: MDHeading, Level: level, Spans: p.ParseInline(strings.TrimSpace(strings.TrimRight(trim[n:], "#")))})
			} else {
				para = append(para, trim)
			}
		case strings.HasPrefix(trim, ">"):
			flush()
			out = append(out, MDBlock{Kind: MDQuote, Spans: p.ParseInline(strings.TrimSpace(strings.TrimPrefix(trim, ">")))})
		case len(trim) > 1 && (trim[0] == '-' || trim[0] == '*' || trim[0] == '+') && trim[1] == ' ':
			flush()
			out = append(out, MDBlock{Kind: MDBullet, Level: min(indent/2, 3), Spans: p.ParseInline(strings.TrimSpace(trim[2:]))})
		default:
			if n, rest, ok := numbered(trim); ok {
				flush()
				out = append(out, MDBlock{Kind: MDNumbered, Level: min(indent/2, 3), Number: n, Spans: p.ParseInline(rest)})
				continue
			}
			// continuation of a list item
			if indent >= 2 && len(para) == 0 && len(out) > 0 && (out[len(out)-1].Kind == MDBullet || out[len(out)-1].Kind == MDNumbered) {
				b := &out[len(out)-1]
				b.Spans = append(b.Spans, MDSpan{Text: " "})
				b.Spans = append(b.Spans, p.ParseInline(trim)...)
				continue
			}
			para = append(para, trim)
		}
	}
	flush()
	return out[:min(len(out), MaxBlocks)]
}

func isRule(s string) bool {
	if len(s) < 3 {
		return false
	}
	c := s[0]
	if c != '-' && c != '*' && c != '_' {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] != c && s[i] != ' ' {
			return false
		}
	}
	return true
}

func numbered(s string) (int, string, bool) {
	i := 0
	for i < len(s) && i < 9 && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 || i+1 >= len(s) || (s[i] != '.' && s[i] != ')') || s[i+1] != ' ' {
		return 0, "", false
	}
	n, _ := strconv.Atoi(s[:i])
	return n, strings.TrimSpace(s[i+2:]), true
}

// ParseInline parses inline markup of one block.
func (p Parser) ParseInline(s string) []MDSpan {
	if len(s) > mdMaxInline {
		return []MDSpan{{Text: s}}
	}
	var out []MDSpan
	var cur strings.Builder
	bold, italic := false, false
	strike := false
	lastStrike := strings.LastIndex(s, "~~")
	// last positions of the markers: "is there a closing marker later" in O(1)
	lastDbl := map[byte]int{'*': strings.LastIndex(s, "**"), '_': strings.LastIndex(s, "__")}
	lastOne := map[byte]int{'*': strings.LastIndexByte(s, '*'), '_': strings.LastIndexByte(s, '_')}
	emit := func() {
		if cur.Len() > 0 {
			out = append(out, MDSpan{Text: cur.String(), Bold: bold, Italic: italic, Strike: strike})
			cur.Reset()
		}
	}
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '\\' && i+1 < len(s) && strings.IndexByte("\\`*_[]()#>-+.!", s[i+1]) >= 0:
			cur.WriteByte(s[i+1])
			i += 2
		case c == '`':
			j := strings.IndexByte(s[i+1:], '`')
			if j < 0 {
				cur.WriteByte(c)
				i++
				continue
			}
			emit()
			out = append(out, MDSpan{Text: s[i+1 : i+1+j], Code: true, Bold: bold, Italic: italic, Strike: strike})
			i += j + 2
		case (c == '*' || c == '_') && i+1 < len(s) && s[i+1] == c:
			// ** toggles bold when a closing marker exists (or closes)
			if bold || lastDbl[c] >= i+2 {
				emit()
				bold = !bold
			} else {
				cur.WriteString(s[i : i+2])
			}
			i += 2
		case c == '*' || c == '_' && (i == 0 || !isWordByte(s[i-1])):
			if italic || (i+1 < len(s) && s[i+1] != ' ' && lastOne[c] > i) {
				emit()
				italic = !italic
			} else {
				cur.WriteByte(c)
			}
			i++
		case c == '_' && italic && (i+1 == len(s) || !isWordByte(s[i+1])):
			emit()
			italic = false
			i++
		case p.Document && strings.HasPrefix(s[i:], "~~") && (strike || lastStrike >= i+2):
			emit()
			strike = !strike
			i += 2
		case p.Document && (strings.HasPrefix(s[i:], "https://") || strings.HasPrefix(s[i:], "http://")):
			j := i
			for j < len(s) && !strings.ContainsRune(" \t<>\"", rune(s[j])) {
				j++
			}
			raw := strings.TrimRight(s[i:j], ".,;:!?)")
			if len(raw) <= 2048 {
				emit()
				out = append(out, MDSpan{Text: raw, URL: raw})
				i += len(raw)
			} else {
				cur.WriteString(s[i:j])
				i = j
			}
		case c == '[' || p.Document && strings.HasPrefix(s[i:], "!["):
			image := c == '!'
			start := i
			if image {
				start++
			}
			if text, target, n, ok := p.mdLink(s[start:]); ok {
				emit()
				out = append(out, MDSpan{Text: text, Image: image, URL: target, Bold: bold, Italic: italic, Strike: strike})
				i = start + n
				continue
			}
			cur.WriteByte(c)
			i++
		default:
			cur.WriteByte(c)
			i++
		}
	}
	emit()
	return out
}

func isWordByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c >= 0x80
}

// Document targets are checked by the renderer against the page scheme.
func (p Parser) mdLink(s string) (text, target string, n int, ok bool) {
	s = s[:min(len(s), 3052)]
	close := strings.Index(s[:min(len(s), 1003)], "](")
	if close < 1 || close > 1000 || strings.IndexByte(s[1:close], '[') >= 0 {
		return "", "", 0, false
	}
	end := strings.IndexByte(s[close+2:], ')')
	if end < 0 || end > 2048 {
		return "", "", 0, false
	}
	raw := strings.TrimSpace(s[close+2 : close+2+end])
	if sp := strings.IndexByte(raw, ' '); sp >= 0 {
		raw = raw[:sp] // drop a title
	}
	if p.Document && raw != "" {
		return s[1:close], raw, close + 2 + end + 1, true
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return "", "", 0, false
	}
	return s[1:close], u.String(), close + 2 + end + 1, true
}

func cells(line string) []string {
	return strings.SplitN(strings.Trim(strings.TrimSpace(line), "|"), "|", 33)
}

func tableStart(head, rule string) bool {
	if !strings.Contains(head, "|") || !strings.Contains(rule, "|") {
		return false
	}
	cols := cells(rule)
	if len(cols) > 32 || len(cols) != len(cells(head)) {
		return false
	}
	for _, col := range cols {
		d := strings.Trim(strings.TrimSpace(col), ":")
		if d == "" || strings.Trim(d, "-") != "" {
			return false
		}
	}
	return true
}
