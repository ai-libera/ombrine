package dataview

import (
	"encoding/csv"
	"fmt"
	"html"
	"io"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"browser/netload"
)

const tableRows = 20
const tableCols = 6

type table struct {
	records                  [][]string
	order                    []int
	cols, first, col, record int
	widths                   [128]int
	header, reverse          bool
	sortKind                 string
	sorted                   int
}

func CSV(ct string) bool {
	return ct == "text/csv" || ct == "text/tab-separated-values" || ct == "text/tsv"
}

// Count separators outside quotes, also bounding record width before csv.Read
// can grow its per-field indexes. Only the first record chooses the dialect.
func dialect(s string, tsv bool) (rune, bool) {
	sep := ','
	if tsv {
		sep = '\t'
	}
	quoted, first := false, true
	commas, tabs, semi, start := 0, 0, 0, 0
	for i := 0; i <= len(s); i++ {
		if i-start > maxField {
			return sep, false
		}
		c := byte('\n')
		if i < len(s) {
			c = s[i]
		}
		if c == '"' {
			quoted = !quoted
			continue
		}
		if quoted {
			continue
		}
		switch c {
		case ',':
			commas++
		case '\t':
			tabs++
		case ';':
			semi++
		case '\n':
			if first && i > start {
				if !tsv {
					if tabs > commas && tabs >= semi {
						sep = '\t'
					} else if semi > commas {
						sep = ';'
					}
				}
				first = false
			}
			if sep == ',' && commas >= 128 || sep == '\t' && tabs >= 128 || sep == ';' && semi >= 128 {
				return sep, false
			}
			commas, tabs, semi, start = 0, 0, 0, i+1
		}
	}
	return sep, true
}

func (v *View) csv(ct, charset string) {
	if charset == "" && !utf8.Valid(v.Body) {
		charset, _ = netload.SniffHTMLEncoding(v.Body, "")
	}
	s, name := netload.DecodeTextWithName(v.Body, charset)
	if len(s) > maxBytes {
		v.sourceEncoding(name)
		v.issue = "limit"
		return
	}
	v.raw = s
	sep, ok := dialect(s, ct != "text/csv")
	if !ok {
		v.issue = "limit"
		return
	}
	r := csv.NewReader(strings.NewReader(s))
	r.Comma = sep
	r.FieldsPerRecord = -1
	t := &table{sorted: -1}
	var pretty strings.Builder
	cells := 0
	for {
		record, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			pos := int(r.InputOffset())
			if e, ok := err.(*csv.ParseError); ok {
				pos = 0
				for line := 1; line < e.Line; line++ {
					j := strings.IndexByte(s[pos:], '\n')
					if j < 0 {
						break
					}
					pos += j + 1
				}
				pos += e.Column - 1
			}
			v.fail(pos)
			return
		}
		cells += len(record)
		if len(record) > 128 || cells > maxNodes || v.stop() {
			v.issue = "limit"
			return
		}
		t.records = append(t.records, record)
		t.cols = max(t.cols, len(record))
		pretty.WriteString(strings.Join(record, "  │  ") + "\n")
	}
	if len(t.records) == 0 {
		v.fail(0)
		return
	}
	// Prefer a distinct non-numeric first row when subsequent rows contain numbers.
	seen := map[string]bool{}
	if len(t.records) > 1 {
		for j, x := range t.records[0] {
			if _, err := strconv.ParseFloat(x, 64); err == nil || seen[x] || x == "" {
				t.header = false
				break
			}
			seen[x] = true
			if j < len(t.records[1]) {
				if _, err := strconv.ParseFloat(t.records[1][j], 64); err == nil {
					t.header = true
				}
			}
		}
	}
	v.pretty = pretty.String()
	v.table = t
	t.reorder("")
}

func (t *table) cell(i, j int) string {
	if i < 0 || i >= len(t.records) || j < 0 || j >= len(t.records[i]) {
		return ""
	}
	return t.records[i][j]
}

func (t *table) reorder(q string) {
	t.order = t.order[:0]
	for i, row := range t.records {
		if i == 0 && t.header {
			continue
		}
		for _, cell := range row {
			if strings.Contains(strings.ToLower(cell), q) {
				t.order = append(t.order, i)
				break
			}
		}
	}
	if t.sorted < 0 {
		return
	}
	numbers := make([]float64, len(t.records))
	valid := make([]bool, len(t.records))
	if t.sortKind == "number" {
		for _, i := range t.order {
			n, err := strconv.ParseFloat(t.cell(i, t.sorted), 64)
			numbers[i], valid[i] = n, err == nil && n == n
		}
	}
	sort.SliceStable(t.order, func(i, j int) bool {
		a, b := t.order[i], t.order[j]
		if t.reverse {
			a, b = b, a
		}
		if valid[a] != valid[b] {
			return valid[a]
		}
		if valid[a] {
			return numbers[a] < numbers[b]
		}
		return t.cell(a, t.sorted) < t.cell(b, t.sorted)
	})
}

func (v *View) tableAction(action, filter string) string {
	t := v.table
	switch action {
	case "prev":
		v.page = max(0, v.page-1)
		return ""
	case "next":
		v.page++
		return ""
	case "header":
		t.header = !t.header
	case "filter":
		v.query = filterQuery(filter)
	case "text", "number":
		t.reverse = t.sorted == t.col && action == t.sortKind && !t.reverse
		t.sorted, t.sortKind = t.col, action
	case "narrow", "wide":
		delta := 4
		if action == "narrow" {
			delta = -4
		}
		t.widths[t.col] = max(6, min(80, t.width(t.col)+delta))
		return ""
	case "back":
		t.first = max(0, t.first-tableCols)
		return ""
	case "forward":
		if t.first+tableCols < t.cols {
			t.first += tableCols
		}
		return ""
	default:
		var i, j int
		if _, err := fmt.Sscanf(action, "col:%d", &j); err == nil && j >= 0 && j < t.cols {
			t.col = j
			if t.header {
				t.record = 0
			}
			return fmt.Sprintf("dv-col-%d", j)
		}
		if _, err := fmt.Sscanf(action, "cell:%d:%d", &i, &j); err == nil && i >= 0 && i < len(t.records) && j >= 0 && j < t.cols {
			t.record, t.col = i, j
			return fmt.Sprintf("dv-cell-%d-%d", i, j)
		}
		return ""
	}
	v.mode = "tree"
	v.page = 0
	t.reorder(v.query)
	return ""
}

func (t *table) width(j int) int {
	if t.widths[j] == 0 {
		return 16
	}
	return t.widths[j]
}

func (v *View) tableOutput() string {
	var b strings.Builder
	t := v.table
	total := max(1, (len(t.order)+tableRows-1)/tableRows)
	v.page = min(v.page, total-1)
	b.WriteString(button("header", headerRow()))
	b.WriteString(button("text", sortText()) + button("number", sortNumber()) + button("narrow", "−") + button("wide", "+"))
	fmt.Fprintf(&b, " [%d,%d] ", t.record+1, t.col+1)
	if t.first > 0 {
		b.WriteString(button("back", "←"))
	}
	if t.first+tableCols < t.cols {
		b.WriteString(button("forward", "→"))
	}
	if v.page > 0 {
		b.WriteString(button("prev", previous()))
	}
	fmt.Fprintf(&b, " %d / %d ", v.page+1, total)
	if v.page+1 < total {
		b.WriteString(button("next", next()))
	}
	b.WriteString(`<div style="overflow:auto;max-height:60vh"><table><thead><tr><th>#</th>`)
	end := min(t.cols, t.first+tableCols)
	for j := t.first; j < end; j++ {
		name := strconv.Itoa(j + 1)
		if t.header {
			name = clip(t.cell(0, j), 128)
		}
		if j == t.sorted {
			if t.reverse {
				name += " ↓"
			} else {
				name += " ↑"
			}
		}
		fmt.Fprintf(&b, `<th style="position:sticky;top:0;background:white"><button type="button" id="dv-col-%d" data-action="col:%d" aria-pressed="%t">%s</button></th>`, j, j, j == t.col, html.EscapeString(name))
	}
	b.WriteString("</tr></thead><tbody>")
	for _, i := range t.order[v.page*tableRows : min(len(t.order), (v.page+1)*tableRows)] {
		fmt.Fprintf(&b, "<tr><th>%d", i+1)
		if len(t.records[i]) != len(t.records[0]) {
			b.WriteString(" ⚠ " + html.EscapeString(ragged()))
		}
		b.WriteString("</th>")
		for j := t.first; j < end; j++ {
			fmt.Fprintf(&b, `<td><button type="button" id="dv-cell-%d-%d" data-action="cell:%d:%d" aria-pressed="%t" style="white-space:pre-wrap;overflow-wrap:anywhere;width:%dem">%s</button></td>`, i, j, i, j, i == t.record && j == t.col, t.width(j), highlight(t.cell(i, j), v.query, 256))
		}
		b.WriteString("</tr>")
	}
	return b.String() + "</tbody></table></div>"
}
