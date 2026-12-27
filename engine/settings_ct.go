package engine

import (
	htmltemplate "html/template"
	"net/url"
	"strings"
	"time"

	"browser/internal/i18n"
	"browser/profile"
)

var ctSettings = htmltemplate.Must(htmltemplate.New("ct").Funcs(i18n.Funcs()).Parse(`
<form action="about:settings" method="get" data-apply="change">{{.C.Hidden}}<input type="hidden" name="op" value="mode">
<div class="opt"><span class="lab">{{T "ct.title" "Certificate Transparency"}}<div class="desc">{{T "ct.desc" "Check public certificates against a log list you choose. Checks pause after ten weeks without a fresh list."}}</div></span><input type="checkbox" name="ct"{{if or .S.List .CForm .S.Busy}} checked{{end}}></div></form>
{{if .S.Failed}}<p class="warn">{{T "ct.error" "Could not load or verify the list. Check the URLs, key and connection."}}</p>{{end}}
{{if .S.Stale}}<p class="warn">{{T "ct.stale" "Certificate Transparency list is out of date"}}</p>{{end}}
{{if .S.Busy}}<form action="about:settings" method="get">{{.C.Hidden}}<button type="submit">{{T "ct.busy" "Downloading… Check status"}}</button></form>
{{else if .CForm}}
<form action="about:settings" method="get">{{.C.Hidden}}
{{if .Review}}
<p>{{T "ct.list" "Log list (v3 JSON, HTTPS)"}}<br><bdi>{{.CForm.List}}</bdi></p>
<input type="hidden" name="list" value="{{.CForm.List}}">
{{if .CForm.Signature}}<p>{{T "ct.sig" "Detached signature (optional, HTTPS)"}}<br><bdi>{{.CForm.Signature}}</bdi></p>
<input type="hidden" name="sig" value="{{.CForm.Signature}}">
<input type="hidden" name="key" value="{{.CForm.Key}}">
{{else}}<p class="warn">{{T "ct.warning" "This list is authenticated only by HTTPS. Download without a signature?"}}</p>{{end}}
<label><input type="checkbox" name="auto"{{if .CForm.Auto}} checked{{end}}> {{T "ct.auto" "Keep the list up to date"}}</label>
<div class="btns"><button type="submit" name="op" value="download">{{T "ct.download" "Download"}}</button>
{{else}}
<label>{{T "ct.list" "Log list (v3 JSON, HTTPS)"}}<input class="wide" type="text" name="list" value="{{.CForm.List}}" maxlength="2048"></label>
<label>{{T "ct.sig" "Detached signature (optional, HTTPS)"}}<input class="wide" type="text" name="sig" value="{{.CForm.Signature}}" maxlength="2048"></label>
<label>{{T "ct.key" "Public key for the signature (PEM)"}}<textarea class="wide" name="key" rows="4" spellcheck="false">{{.CForm.Key}}</textarea></label>
<div class="btns"><button type="submit" name="op" value="review">{{T "common.continue" "Continue"}}</button>
{{end}}
<button type="submit" name="op" value="cancel">{{T "common.cancel" "Cancel"}}</button></div></form>
{{else if .S.List}}
<p><bdi>{{.S.List}}</bdi> {{.Date}}<br><bdi>{{.S.Signature}}</bdi></p>
{{if not .S.Signature}}<p>{{T "ct.warning" "This list is authenticated only by HTTPS. Download without a signature?"}}</p>{{end}}
{{if .S.Auto}}<p>✓ {{T "ct.auto" "Keep the list up to date"}}</p>{{end}}
<form action="about:settings" method="get">{{.C.Hidden}}
<button type="submit" name="op" value="refresh">{{T "ct.refresh" "Refresh"}}</button>
<button type="submit" name="op" value="edit">{{T "common.edit" "Edit"}}</button></form>
{{end}}`))

func renderCT(c *SettingsContext) htmltemplate.HTML {
	if c.Profile == nil {
		return ""
	}
	s := c.Profile.CTStatus()
	date := ""
	if !s.Published.IsZero() {
		date = s.Published.UTC().Format(time.RFC3339)
	}
	var b strings.Builder
	if err := ctSettings.Execute(&b, map[string]any{"C": c, "S": s, "CForm": c.ctForm, "Review": c.ctReview, "Date": date}); err != nil {
		return ""
	}
	return htmltemplate.HTML(b.String())
}

func ctAction(c *SettingsContext, f url.Values) string {
	if c.Profile == nil {
		return ""
	}
	c.ctForm, c.ctReview = nil, false
	v := profile.CTProvider{List: strings.TrimSpace(f.Get("list")), Signature: strings.TrimSpace(f.Get("sig")), Key: strings.TrimSpace(f.Get("key")), Auto: f.Get("auto") == "on"}
	switch f.Get("op") {
	case "mode":
		if f.Get("ct") == "on" {
			c.ctForm = &profile.CTProvider{}
			return ""
		}
		if c.Profile.DisableCT() {
			return ""
		}
	case "edit":
		v = c.Profile.CTStatus().CTProvider
		c.ctForm = &v
		return ""
	case "review":
		c.ctForm = &v
		if v.Valid() {
			c.ctReview = true
			return ""
		}
	case "refresh":
		if c.Profile.DownloadCT(c.Profile.CTStatus().CTProvider) {
			return ""
		}
	case "download":
		if c.Profile.DownloadCT(v) {
			return ""
		}
	default:
		return ""
	}
	return i18n.T("ct.error", "Could not load or verify the list. Check the URLs, key and connection.")
}

func init() {
	RegisterSettingsSection(SettingsSection{ID: "ct", Title: "Certificate Transparency", TitleMsg: i18n.M("ct.title", "Certificate Transparency"), Group: SettingsGroupPrivacy, Order: 216, Render: renderCT, Action: ctAction})
}
