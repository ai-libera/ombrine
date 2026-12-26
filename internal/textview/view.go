package textview

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"browser/internal/i18n"
)

type View struct {
	Text, Lang                                    string
	Markdown, Local, Raw, Images, NoWrap, Partial bool
	Tabs                                          int
}

func New(text, lang string, md, local, partial bool) View {
	var b strings.Builder
	lines := 1
	for _, c := range strings.ReplaceAll(text[:min(len(text), MaxBytes)], "\r\n", "\n") {
		if c == '\r' {
			c = '\n'
		}
		if c == '\n' {
			lines++
		}
		if b.Len() >= MaxBytes || lines > maxLines {
			partial = true
			break
		}
		if c != '\n' && c != '\t' && (unicode.IsControl(c) || unicode.Is(unicode.Bidi_Control, c)) {
			fmt.Fprintf(&b, "[U+%04X]", c)
		} else {
			b.WriteRune(c)
		}
	}
	return View{Text: b.String(), Lang: language(lang), Markdown: md, Local: local, Partial: partial || len(text) > MaxBytes, Tabs: 4}
}

const Style = `
body{margin:1em;font:16px/1.55 sans-serif;color:#222831;background:#fff;overflow-wrap:anywhere}
main,nav{max-width:48em;margin:auto}
a,.kw{color:#154fb0}
.str,.add{color:#116332}
.num,.del{color:#a72437}
.comment,.line::before{color:#586674}
header{margin-bottom:1em}
button,input{font:inherit;margin:3px}
pre,code{font-family:monospace;background:#f2f5f8}
pre{padding:1em;white-space:pre-wrap;tab-size:4}
.source{padding-left:5em;font-size:14px}
.nowrap{white-space:pre;overflow-wrap:normal}
.t2{tab-size:2}.t8{tab-size:8}
.line::before{content:attr(data-line);display:inline-block;width:4em;margin-left:-5em;margin-right:1em;text-align:right;user-select:none}
blockquote{border-left:4px solid #8794a2;padding-left:1em}
img{max-width:100%}
table{border-collapse:collapse}
th,td{border:1px solid #8794a2;padding:.3em .6em}
ul,ol{margin:0}
.depth1{margin-left:1em}.depth2{margin-left:2em}.depth3{margin-left:3em}
@media screen and (prefers-color-scheme:dark){
 body{background:#191d24;color:#eef2f6}
 pre,code{background:#252c36}
 a,.kw{color:#92baff}.str,.add{color:#92dfad}.num,.del{color:#ff9aab}
 .comment,.line::before{color:#b5c2d1}
}
@media print{header,nav{display:none}.nowrap{white-space:pre-wrap;overflow-wrap:anywhere}}
`

func button(id, label string) string {
	return `<button type="button" id="tv-` + id + `" data-textview="` + id + `">` + escape(label) + `</button>`
}

// Body builds only the active view, so find and print see one copy.
func (v View) Body() string {
	var r renderer
	bar := ""
	if v.Partial {
		bar += "<p>" + escape(i18n.T("textview.partial", "Preview shortened. Save the original to read the rest.")) + "</p>"
	}
	bar += "<header>"
	if v.Markdown && !v.Raw {
		toc := r.markdown(v)
		bar += button("raw", i18n.T("textview.raw", "Raw"))
		if r.images > 0 && !v.Images {
			bar += button("images", i18n.T("textview.images", "Load images"))
		}
		bar += "</header>"
		if toc != "" {
			bar += "<nav><strong>" + escape(i18n.T("textview.contents", "Contents")) + "</strong><ol>" + toc + "</ol></nav>"
		}
		return bar + "<main>" + r.String() + "</main>"
	}
	if v.Markdown {
		bar += button("raw", i18n.T("textview.render", "Rendered"))
	}
	class, wrap, tabs := v.SourceControls()
	bar += button("wrap", wrap) + button("tabs", tabs)
	goLine := i18n.T("textview.line", "Go to line")
	bar += `<input id="line" size="5" maxlength="5" inputmode="numeric" aria-label="` + escape(goLine) + `">` + button("line", goLine) + "</header>"
	r.WriteString(`<pre id="source" class="` + class + `">`)
	for i, line := range strings.Split(v.Text, "\n") {
		if i > 0 {
			r.WriteByte('\n')
		}
		n := strconv.Itoa(i + 1)
		r.WriteString(`<span class="line" id="L` + n + `" data-line="` + n + `">`)
		r.line(line, v.Lang)
		r.WriteString("</span>")
	}
	return bar + r.String() + "</pre>"
}

// SourceControls lets a toggle restyle existing lines without reparsing.
func (v View) SourceControls() (class, wrap, tabs string) {
	wrap = i18n.T("textview.unwrap", "Disable wrapping")
	class = "source t" + strconv.Itoa(v.Tabs)
	if v.NoWrap {
		class += " nowrap"
		wrap = i18n.T("textview.wrap", "Wrap lines")
	}
	tabs = i18n.T("textview.tabs", "Tab width") + " " + strconv.Itoa(v.Tabs)
	return
}
