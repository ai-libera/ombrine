package engine

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"browser/internal/i18n"
)

// Bound the work on the inspector loop even for a custom InspectTarget.
// A page bounds both bytes (a minified line) and line boxes (pretty JSON).
const (
	inspectBodyLimit = 256 << 10
	inspectBodyPage  = 8 << 10
	inspectBodyLines = 96
)

type inspectResponseView struct {
	Text, Note  string
	JSON, Raw   bool
	Page, Pages int
}

func (s *inspectNetworkState) response(v InspectResponse, mime string) (out inspectResponseView) {
	switch {
	case v.Expired:
		out.Note = i18n.T("inspectnetwork.expired", "This response body is no longer in the log.")
		return
	case v.Incomplete:
		out.Note = i18n.T("inspectnetwork.incomplete", "The response body was not received in full.")
		return
	case v.Binary:
		out.Note = i18n.T("inspectnetwork.binary", "Only UTF-8 text responses can be displayed.")
		return
	case v.Text == "":
		out.Note = i18n.T("inspectnetwork.empty", "The response body is empty.")
		return
	}
	text := v.Text
	if len(text) > inspectBodyLimit {
		text, v.Truncated = text[:inspectBodyLimit], true
	}
	if v.Truncated {
		// A byte limit can split one UTF-8 rune. Drop only that suffix.
		i := len(text) - 1
		for i > 0 && len(text)-i < utf8.UTFMax && !utf8.RuneStart(text[i]) {
			i--
		}
		if !utf8.FullRuneInString(text[i:]) {
			text = text[:i]
		}
		out.Note = i18n.T("inspectnetwork.truncated", "Truncated response. Only the beginning was recorded.")
	}
	if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		out.Note = i18n.T("inspectnetwork.binary", "Only UTF-8 text responses can be displayed.")
		return
	}

	mt, _, _ := strings.Cut(mime, ";")
	mt = strings.ToLower(strings.TrimSpace(mt))
	if !v.Truncated && (mt == "application/json" || mt == "text/json" || strings.HasSuffix(mt, "+json")) {
		switch {
		case !json.Valid([]byte(text)):
			out.Note = i18n.T("inspectnetwork.invalid", "Invalid JSON. Showing the original text.")
		case !inspectCanIndent(text):
			out.Note = i18n.T("inspectnetwork.limit", "JSON is too large or deeply nested to format. Showing the original text.")
		default:
			out.JSON, out.Raw = true, s.raw
			if !out.Raw {
				// Indent preserves key order, duplicate keys and number spelling.
				var b bytes.Buffer
				if json.Indent(&b, []byte(text), "", "  ") == nil {
					text = b.String()
				}
			}
		}
	}
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	if clean := inspectText(text, 0); clean != text {
		text = clean
		out.Note = strings.TrimSpace(out.Note + " " + i18n.T("inspectnetwork.cleaned", "Control characters were hidden."))
	}

	// No body text or navigation offsets are stored on inspectDoc or in
	// the view URL. Recompute the page bounds from the current entry.
	start, lines := 0, 0
	emit := func(end int) {
		if out.Pages <= s.page {
			out.Text, out.Page = text[start:end], out.Pages+1
		}
		out.Pages++
		start, lines = end, 0
	}
	for i, r := range text {
		if i-start+utf8.RuneLen(r) > inspectBodyPage || lines >= inspectBodyLines {
			emit(i)
		}
		if r == '\n' {
			lines++
		}
	}
	emit(len(text))
	s.page = out.Page - 1
	return out
}

// Preflight indentation of already validated JSON. Bound both depth and
// expanded bytes before json.Indent can allocate output. Its additions are
// a space after a colon and at most one indented newline per delimiter.
func inspectCanIndent(text string) bool {
	size, depth, quoted := len(text), 0, false
	for i := 0; i < len(text); i++ {
		c := text[i]
		if quoted {
			if c == '\\' {
				i++
			} else if c == '"' {
				quoted = false
			}
			continue
		}
		switch c {
		case '"':
			quoted = true
		case ':':
			size++
		case '[', '{':
			depth++
			size += 1 + 2*depth
		case ']', '}':
			depth--
			size += 1 + 2*depth
		case ',':
			size += 1 + 2*depth
		}
		if size > inspectBodyLimit || depth > 32 {
			return false
		}
	}
	return true
}

// Inside with .Detail. All original and formatted body text goes through
// html/template as plain text in a pre, never into a URL or markup context.
const inspectNetworkDetailHTML = `
{{if .Views}}
<form class="tabs netviews" action="about:inspect" method="post">
<input type="hidden" name="op" value="netdetail"><input type="hidden" name="document" value="{{$.Document}}"><input type="hidden" name="request" value="{{.N}}">
<button type="submit" name="cmd" value="headers"{{if not .Panel}} class="on" aria-current="true"{{end}}>{{T "inspectnetwork.headers" "Headers"}}</button>
<button type="submit" name="cmd" value="response"{{if eq .Panel "response"}} class="on" aria-current="true"{{end}}>{{T "inspectnetwork.response" "Response"}}</button>
<button type="submit" name="cmd" value="timing"{{if eq .Panel "timing"}} class="on" aria-current="true"{{end}}>{{T "inspectnetwork.timing" "Timing"}}</button>
{{if .Caller}}<button type="submit" class="link" name="cmd" value="source">{{T "inspectpage.k_initiator" "Initiator"}} · {{.Caller}}</button>{{end}}
{{if eq .Panel "response"}}{{with .Response}}
{{if .JSON}}
<button type="submit" name="cmd" value="pretty"{{if not .Raw}} class="on" aria-current="true"{{end}}>{{T "inspectnetwork.pretty" "Format JSON"}}</button>
<button type="submit" name="cmd" value="raw"{{if .Raw}} class="on" aria-current="true"{{end}}>{{T "inspectnetwork.raw" "Raw"}}</button>
{{end}}
{{if gt .Pages 1}}
<button type="submit" name="cmd" value="previous"{{if le .Page 1}} disabled{{end}}>{{T "inspectpage.previous" "Previous"}}</button>
<span class="small">{{.Page}} / {{.Pages}}</span>
<button type="submit" name="cmd" value="next"{{if ge .Page .Pages}} disabled{{end}}>{{T "inspectpage.next" "Next"}}</button>
{{end}}
{{end}}{{end}}
</form>
{{if eq .Panel "response"}}{{with .Response}}
{{if .Note}}<p class="note">{{.Note}}</p>{{end}}
{{if gt .Pages 2}}
<form class="tabs netviews" action="about:inspect" method="post">
<input type="hidden" name="op" value="netdetail"><input type="hidden" name="document" value="{{$.Document}}"><input type="hidden" name="request" value="{{$.Detail.N}}"><input type="hidden" name="cmd" value="seek">
<input type="text" name="bodypage" value="{{.Page}}" maxlength="5" aria-label="{{T "pdfview.go_to_page" "Go to page"}}"><button type="submit">{{T "pdfview.go_to_page" "Go to page"}}</button>
</form>{{end}}
{{if .Text}}<pre class="responsebody"><code>{{.Text}}</code></pre>{{end}}
{{end}}{{else if eq .Panel "timing"}}
<table class="kv">{{range .Timings}}<tr><td class="k">{{.K}}</td><td class="v">{{.V}}</td></tr>{{end}}</table>
{{if .TimingNote}}<p class="note">{{.TimingNote}}</p>{{end}}
{{end}}
{{end}}
`
