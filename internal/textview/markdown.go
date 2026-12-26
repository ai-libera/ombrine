package textview

import (
	"net/url"
	"strconv"
	"strings"

	"browser/internal/markdown"
)

var parser = markdown.Parser{Document: true}

// Keep relative references relative. Expanding a long base for every
// short link could multiply the output size.
func target(raw string, local, image bool) bool {
	if raw == "" || len(raw) > 2048 || strings.ContainsAny(raw, "\\\r\n\t") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Opaque != "" {
		return false
	}
	if u.IsAbs() {
		return (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != ""
	}
	if strings.HasPrefix(raw, "//") {
		return !local && u.Hostname() != ""
	}
	if local && image {
		name := strings.TrimPrefix(u.Path, "./")
		return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\\:") && u.Host == ""
	}
	return !strings.Contains(strings.SplitN(raw, "/", 2)[0], ":")
}

func (r *renderer) inline(spans []markdown.MDSpan, v View) {
	for _, sp := range spans {
		text := escape(sp.Text)
		if sp.Image {
			if r.images < 64 && target(sp.URL, v.Local, true) {
				r.images++
				if v.Images {
					r.WriteString(`<img alt="` + text + `" src="` + escape(sp.URL) + `">`)
					continue
				}
			}
			text = "[" + text + "]"
		} else if r.runs < maxRuns {
			if sp.Code {
				text = "<code>" + text + "</code>"
				r.runs++
			}
			if sp.Bold {
				text = "<strong>" + text + "</strong>"
				r.runs++
			}
			if sp.Italic {
				text = "<em>" + text + "</em>"
				r.runs++
			}
			if sp.Strike {
				text = "<s>" + text + "</s>"
				r.runs++
			}
			if target(sp.URL, v.Local, false) {
				href := escape(sp.URL)
				text = `<a href="` + href + `" title="` + href + `">` + text + `</a>`
				r.runs++
			}
		}
		r.WriteString(text)
	}
}

func (r *renderer) markdown(v View) string {
	var toc strings.Builder
	headings := 0
	for _, b := range parser.ParseMarkdown(v.Text) {
		switch b.Kind {
		case markdown.MDCode:
			lang := language(strings.Fields(b.Lang + " _")[0])
			r.WriteString("<pre><code>")
			for i, line := range strings.Split(b.Code, "\n") {
				if i > 0 {
					r.WriteByte('\n')
				}
				r.line(line, lang)
			}
			r.WriteString("</code></pre>")
		case markdown.MDRule:
			r.WriteString("<hr>")
		case markdown.MDTable:
			r.WriteString("<table>")
			for i, row := range b.Rows {
				if r.runs+len(row) > maxRuns {
					r.WriteString("<tr><td>" + escape(strings.Join(row, " | ")) + "</td></tr>")
					continue
				}
				tag := "td"
				if i == 0 {
					tag = "th"
				}
				r.WriteString("<tr>")
				for _, cell := range row {

					r.runs++
					r.WriteString("<" + tag + ">")
					r.inline(parser.ParseInline(strings.TrimSpace(cell)), v)
					r.WriteString("</" + tag + ">")
				}
				r.WriteString("</tr>")
			}
			r.WriteString("</table>")
		default:
			open, close := "<p>", "</p>"
			switch b.Kind {
			case markdown.MDHeading:
				headings++
				id := "md-" + strconv.Itoa(headings)
				tag := "h" + strconv.Itoa(b.Level)
				open, close = "<"+tag+` id="`+id+`">`, "</"+tag+">"
				if headings <= 100 {
					toc.WriteString(`<li><a href="#` + id + `">`)
					for _, sp := range b.Spans {
						toc.WriteString(escape(sp.Text))
					}
					toc.WriteString("</a></li>")
				}
			case markdown.MDQuote:
				open, close = "<blockquote>", "</blockquote>"
			case markdown.MDBullet, markdown.MDNumbered:
				open, close = `<ul class="depth`+strconv.Itoa(b.Level)+`"><li>`, "</li></ul>"
				if b.Kind == markdown.MDNumbered {
					open, close = `<ol start="`+strconv.Itoa(b.Number)+`"><li>`, "</li></ol>"
				}
				if len(b.Spans) > 0 {
					s := b.Spans[0].Text
					if strings.HasPrefix(s, "[ ] ") {
						b.Spans[0].Text = "☐ " + s[4:]
					} else if strings.HasPrefix(s, "[x] ") || strings.HasPrefix(s, "[X] ") {
						b.Spans[0].Text = "☑ " + s[4:]
					}
				}
			}
			r.WriteString(open)
			r.inline(b.Spans, v)
			r.WriteString(close)
		}
	}
	return toc.String()
}
