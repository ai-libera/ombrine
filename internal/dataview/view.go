// Package dataview builds bounded, script-free previews of navigation responses.
package dataview

import (
	"fmt"
	"html"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"browser/internal/i18n"
	"browser/netload"
)

const (
	maxBytes = 4 << 20
	maxField = 128 << 10
	maxNodes = 32000
	maxDepth = 64
	pageSize = 48
	chunk    = 8192
)

type row struct {
	label, value, path string
	depth, parent      int
	open, warn         bool
}

type View struct {
	table                                    *table
	decoders                                 []netload.Decoder
	Body                                     []byte
	raw, pretty, headers, issue, mode, query string
	offset, page, selected                   int
	rows                                     []row
	visible                                  []int
	stop                                     func() bool
}

// Reservation estimates temporary preview work. Oversized responses skip indexing.
func Reservation(size int) int64 {
	if size > maxBytes {
		return 0
	}
	return 64<<10 + 4*int64(size)
}

// Weight estimates retained bytes, including the original download. JSON
// values slice raw and XML subtrees share the indented source.
func (v *View) Weight() int64 {
	n := int64(cap(v.Body)) + int64(len(v.raw)+len(v.pretty)+len(v.headers)) + 4096
	n += int64(cap(v.rows) * 80)
	for _, r := range v.rows {
		n += int64(len(r.label) + len(r.path))
	}
	if t := v.table; t != nil {
		n += int64(cap(t.records) * 32)
		for _, record := range t.records {
			n += int64(len(record) * 16)
			for _, cell := range record {
				n += int64(len(cell))
			}
		}
	}
	if len(v.decoders) > 0 {
		n += int64(len(v.Body)/chunk+1) * 128
	}
	return n
}

func newView(body []byte, h http.Header) *View {
	v := &View{Body: body, mode: "tree"}
	var keys []string
	for k := range h {
		if len(keys) >= 2048 {
			break
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var headers strings.Builder
allHeaders:
	for _, k := range keys {
		for _, value := range h[k] {
			if headers.Len()+len(k)+len(value) > 128<<10 {
				headers.WriteString("…")
				break allHeaders
			}
			fmt.Fprintf(&headers, "%s: %s\n", k, value)
		}
	}
	v.headers = headers.String()
	return v
}

// Keep sniffing and paging from cutting through a UTF-8 rune.
// Bound the scan even for a run of invalid continuation bytes.
func runeBoundary(body []byte, n int) int {
	if n >= len(body) {
		return len(body)
	}
	if utf8.RuneStart(body[n]) {
		return n
	}
	for i := n - 1; i >= 0 && n-i < utf8.UTFMax; i-- {
		if utf8.RuneStart(body[i]) {
			if _, size := utf8.DecodeRune(body[i:]); i+size > n {
				return i
			}
			break
		}
	}
	return n
}

// Source keeps Save and paging available without building a data index.
func Source(body []byte, ct, charset string, h http.Header) *View {
	v := newView(body, h)
	v.mode, v.issue = "raw", "limit"
	if CSV(ct) {
		prefix := body[:runeBoundary(body, 1024)]
		if charset == "" && !utf8.Valid(prefix) {
			charset, _ = netload.SniffHTMLEncoding(prefix, "")
		}
		_, name := netload.DecodeTextWithName(prefix, charset)
		v.sourceEncoding(name)
	} else if !JSON(ct) {
		v.xmlSource(charset)
	}
	return v
}

func Open(body []byte, ct, charset string, h http.Header, terminal bool, stop func() bool) *View {
	if len(body) > maxBytes {
		return Source(body, ct, charset, h)
	}
	v := newView(body, h)
	v.stop = stop
	switch {
	case CSV(ct):
		v.csv(ct, charset)
	case JSON(ct):
		v.raw = string(body)
		v.json(ct == "application/x-ndjson" || ct == "application/jsonl")
	default:
		v.xml(charset)
	}
	v.stop = nil
	if v.issue != "" {
		v.mode = "raw"
		v.rows = nil
		v.pretty = ""
	} else if terminal {
		v.mode = "pretty"
	}
	v.rebuild()
	return v
}

func (v *View) fail(pos int) { v.issue = "error"; v.offset = pos + 1 }

func (v *View) branch(i int) bool { return i+1 < len(v.rows) && v.rows[i+1].parent == i }

func (v *View) rebuild() {
	v.visible = v.visible[:0]
	hidden := -1
	for i, r := range v.rows {
		if v.query != "" {
			if !strings.Contains(strings.ToLower(r.label), v.query) {
				continue
			}
		} else {
			if hidden >= 0 && r.depth > hidden {
				continue
			}
			hidden = -1
			if !r.open {
				hidden = r.depth
			}
		}
		v.visible = append(v.visible, i)
	}
}

func (v *View) path(i int) string {
	var parts []string
	for ; i >= 0; i = v.rows[i].parent {
		parts = append(parts, v.rows[i].path)
	}
	var b strings.Builder
	for j := len(parts) - 1; j >= 0; j-- {
		b.WriteString(parts[j])
	}
	return b.String()
}

func (v *View) Copy(path bool) string {
	if t := v.table; t != nil {
		if path {
			return fmt.Sprintf("$[%d][%d]", t.record, t.col)
		}
		return t.cell(t.record, t.col)
	}
	if v.selected < 0 || v.selected >= len(v.rows) {
		return ""
	}
	if path {
		return v.path(v.selected)
	}
	return v.rows[v.selected].value
}

func (v *View) move(i int) string {
	if len(v.visible) == 0 {
		return ""
	}
	i = max(0, min(i, len(v.visible)-1))
	v.page = i / pageSize
	v.selected = v.visible[i]
	return "dv-" + strconv.Itoa(v.selected)
}

// Act returns the ID to focus after replacing the visible page.
func (v *View) Act(action, filter, depth string) string {
	if v.table != nil && action != "tree" && action != "pretty" && action != "headers" && action != "raw" && (v.mode == "tree" || action == "filter") {
		return v.tableAction(action, filter)
	}
	switch action {
	case "tree", "raw", "pretty", "headers":
		v.mode = action
		v.page = 0
	case "prev":
		v.page = max(0, v.page-1)
	case "next":
		if v.mode != "raw" || len(v.decoders) == 0 || v.page+1 < len(v.decoders) {
			v.page++
		}
	case "expand", "collapse", "depth", "filter":
		n, _ := strconv.Atoi(depth)
		if action == "expand" {
			n = maxDepth + 1
		}
		if action == "collapse" {
			n = 0
		}
		if action != "filter" {
			v.query = ""
			for i := range v.rows {
				v.rows[i].open = v.rows[i].depth < n
			}
		} else {
			v.query = filterQuery(filter)
		}
		v.mode = "tree"
		v.page = 0
		v.rebuild()
		return v.move(0)
	default:
		cmd, s, _ := strings.Cut(action, ":")
		i, err := strconv.Atoi(s)
		if err != nil || i < 0 || i >= len(v.rows) {
			return ""
		}
		at := sort.SearchInts(v.visible, i)
		r := &v.rows[i]
		switch cmd {
		case "ArrowUp":
			return v.move(at - 1)
		case "ArrowDown":
			return v.move(at + 1)
		case "Home":
			return v.move(0)
		case "End":
			return v.move(len(v.visible) - 1)
		case "ArrowLeft":
			if !r.open || !v.branch(i) {
				if r.parent >= 0 {
					return v.move(sort.SearchInts(v.visible, r.parent))
				}
			} else {
				r.open = false
			}
		case "ArrowRight":
			if r.open && v.branch(i) {
				return v.move(at + 1)
			}
			r.open = true
		case "row":
			r.open = !r.open
		}
		v.rebuild()
		return v.move(at)
	}
	return ""
}

// A display ellipsis would become part of the search term.
func filterQuery(s string) string {
	n := 0
	for i := range s {
		if n == 128 {
			s = s[:i]
			break
		}
		n++
	}
	return strings.ToLower(s)
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

// Include the hit even if it is past the end of a long label.
func highlight(s, q string, n int) string {
	if q != "" {
		// Map case-folded positions by rune: lowercasing can change byte lengths.
		lower := strings.ToLower(s)
		if i := strings.Index(lower, q); i >= 0 {
			a := utf8.RuneCountInString(lower[:i])
			b := a + utf8.RuneCountInString(q)
			r := []rune(s)
			if b <= len(r) {
				left := string(r[:a])
				if a > n/2 {
					left = "…" + string(r[a-n/2:a])
				}
				return html.EscapeString(left) + "<mark>" + html.EscapeString(string(r[a:b])) + "</mark>" + html.EscapeString(clip(string(r[b:]), n/2))
			}
		}
	}
	return html.EscapeString(clip(s, n))
}

func button(id, label string) string {
	return `<button type="button" data-action="` + id + `">` + html.EscapeString(label) + `</button> `
}

func (v *View) HTML() string {
	var b strings.Builder
	b.WriteString(`<!doctype html><html lang="` + i18n.Current().Tag() + `"><title>` + html.EscapeString(title()) + `</title><style>
 body{font:15px sans-serif;margin:12px;color:#192838;background:white}
 button,input{font:inherit;padding:5px;margin:2px;border:1px solid #8799ad;border-radius:4px;background:#f3f6fa;color:#192838}
 button:hover,button[aria-selected=true],button[aria-pressed=true]{background:#d7eaff}
 button:focus,input:focus{outline:2px solid #005abb}
 header{position:sticky;top:0;background:white;z-index:2;padding-bottom:6px}
 pre,td,th,button[role=treeitem]{white-space:pre-wrap;overflow-wrap:anywhere;font:14px monospace;text-align:left}
 button[role=treeitem]{border:0;max-width:90%}
 </style><body translate="no"><header>`)
	if v.issue == "" {
		name := tree()
		if v.table != nil {
			name = tableName()
		}
		b.WriteString(button("tree", name))
	}
	b.WriteString(button("raw", raw()))
	if v.issue == "" {
		b.WriteString(button("pretty", pretty()))
	}
	b.WriteString(button("headers", headers()) + button("save", save()))
	if v.issue == "" {
		b.WriteString(`<div><input id="dv-filter" autocomplete="off" spellcheck="false" maxlength="128" aria-label="` + html.EscapeString(filter()) + `" size="14">` + button("filter", filter()))
		if v.table == nil {
			b.WriteString(button("expand", expand()) + button("collapse", collapse()) + `<input id="dv-depth" size="2" value="2" aria-label="` + html.EscapeString(depth()) + `">` + button("depth", depth()))
		}
		b.WriteString(button("copy", copyValue()) + button("path", copyPath()) + "</div>")
	}
	b.WriteString(`</header><main id="dv-output">` + v.Output() + "</main></body></html>")
	return b.String()
}

func (v *View) Output() string {
	if v.table != nil && v.mode == "tree" {
		return v.tableOutput()
	}
	var b strings.Builder
	switch v.issue {
	case "limit":
		b.WriteString(html.EscapeString(limit()))
	case "error":
		b.WriteString(html.EscapeString(parseError(v.offset)))
	case "xssi":
		b.WriteString(html.EscapeString(xssi()))
	}
	total := (len(v.visible) + pageSize - 1) / pageSize
	src := v.pretty
	if v.mode == "raw" {
		src = v.raw
	}
	if v.mode == "headers" {
		src = v.headers
	}
	if v.mode != "tree" {
		size := len(src)
		if v.mode == "raw" && v.raw == "" {
			size = len(v.Body)
		}
		total = (size + chunk - 1) / chunk
	}
	total = max(1, total)
	v.page = min(v.page, total-1)
	b.WriteString(`<div role="status">`)
	if v.page > 0 {
		b.WriteString(button("prev", "◀ "+previous()))
	}
	fmt.Fprintf(&b, "%d / %d ", v.page+1, total)
	if v.page+1 < total {
		b.WriteString(button("next", next()+" ▶"))
	}
	b.WriteString("</div>")
	if v.mode != "tree" {
		lo := v.page * chunk
		hi := lo + chunk
		if v.mode == "raw" && len(v.decoders) > 0 {
			src = v.decodePage(lo, min(hi, len(v.Body)))
		} else if v.mode == "raw" && v.raw == "" {
			src = string(v.Body[runeBoundary(v.Body, lo):runeBoundary(v.Body, hi)])
		} else {
			hi = min(hi, len(src))
			for j := 0; j < 3 && lo > 0 && lo < len(src) && !utf8.RuneStart(src[lo]); j++ {
				lo--
			}
			for j := 0; j < 3 && hi > 0 && hi < len(src) && !utf8.RuneStart(src[hi]); j++ {
				hi--
			}
			src = src[lo:hi]
		}
		return b.String() + "<pre><span>" + html.EscapeString(src) + "</span></pre>"
	}
	b.WriteString(`<div role="tree">`)
	for _, i := range v.visible[v.page*pageSize : min(len(v.visible), (v.page+1)*pageSize)] {
		r := v.rows[i]
		prefix, aria := "· ", ""
		if v.branch(i) {
			prefix = "▸ "
			if r.open {
				prefix = "▾ "
			}
			aria = fmt.Sprintf(` aria-expanded="%t"`, r.open)
		}
		if r.warn {
			prefix += "⚠ " + html.EscapeString(duplicate()) + " "
		}
		fmt.Fprintf(&b, `<div style="padding-left:%dem"><button type="button" role="treeitem" id="dv-%d" data-action="row:%d" aria-level="%d" aria-selected="%t"%s>%s%s</button></div>`, min(r.depth, 12), i, i, r.depth+1, i == v.selected, aria, prefix, highlight(r.label, v.query, 512))
	}
	return b.String() + "</div>"
}

// Keep the decoder state at each visited page boundary. A split character
// is emitted on the page where it finishes, even after paging backwards.
func (v *View) decodePage(lo, hi int) string {
	d := v.decoders[v.page]
	out, _ := d.Decode(nil, v.Body[lo:hi], hi == len(v.Body), false)
	if hi < len(v.Body) && len(v.decoders) == v.page+1 {
		v.decoders = append(v.decoders, d)
	}
	s := string(out)
	if lo == 0 {
		s = strings.TrimPrefix(s, "\ufeff")
	}
	return s
}
