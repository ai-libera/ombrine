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
<div class="modal"><div class="dlg" role="dialog" aria-modal="true" aria-labelledby="ct-title" style="overflow-wrap:anywhere">
<h2 id="ct-title">{{T "ct.title" "Certificate Transparency"}}</h2>
<form action="about:settings" method="get">{{.C.Hidden}}
{{if .Review}}
<p>{{T "ct.list" "Log list (JSON, HTTPS)"}}<br><bdi>{{.CForm.List}}</bdi></p>
<input type="hidden" name="list" value="{{.CForm.List}}">
{{if .CForm.Signature}}<p>{{T "ct.sig" "Detached signature (optional, HTTPS)"}}<br><bdi>{{.CForm.Signature}}</bdi></p>
<input type="hidden" name="sig" value="{{.CForm.Signature}}">
<input type="hidden" name="key" value="{{.CForm.Key}}">
{{else}}<p class="warn">{{T "ct.warning" "This list is authenticated only by HTTPS. Download without a signature?"}}</p>{{end}}
<label><input type="checkbox" name="auto"{{if .CForm.Auto}} checked{{end}}> {{T "ct.auto" "Keep the list up to date"}}</label>
<div class="acts2"><button type="submit" name="op" value="download" class="primary" data-guard>{{T "ct.download" "Download"}}</button>
{{else}}
<label class="f">{{T "ct.list" "Log list (JSON, HTTPS)"}}<input class="wide" type="text" name="list" autofocus value="{{.CForm.List}}" maxlength="2048"></label>
<label class="f">{{T "ct.sig" "Detached signature (optional, HTTPS)"}}<input class="wide" type="text" name="sig" value="{{.CForm.Signature}}" maxlength="2048"></label>
<label class="f">{{T "ct.key" "Public key for the signature (PEM)"}}<textarea class="wide" name="key" rows="4" maxlength="8192" spellcheck="false">{{.CForm.Key}}</textarea></label>
<div class="acts2"><button type="submit" name="op" value="review">{{T "common.continue" "Continue"}}</button>
{{end}}
<button type="submit" name="op" value="cancel" data-cancel>{{T "common.cancel" "Cancel"}}</button></div></form></div></div>
{{else if .S.List}}
<p><bdi>{{.S.List}}</bdi>{{if .Date}}<br>{{if .S.Published.IsZero}}{{T "ct.checked" "Age from last verified download"}}{{else}}{{T "ct.published" "Age from list publication"}}{{end}} · {{.Date}}{{end}}<br><bdi>{{.S.Signature}}</bdi></p>
{{if not .S.Signature}}<p>{{T "ct.warning" "This list is authenticated only by HTTPS. Download without a signature?"}}</p>{{end}}
{{if .S.Auto}}<p>✓ {{T "ct.auto" "Keep the list up to date"}}</p>{{end}}
<form action="about:settings" method="get">{{.C.Hidden}}
<button type="submit" name="op" value="refresh">{{T "ct.refresh" "Refresh"}}</button>
<button type="submit" name="op" value="edit">{{T "common.edit" "Edit"}}</button></form>
{{end}}`))

func ctAgeDate(s profile.CTStatus) time.Time {
	if s.Published.IsZero() {
		return s.Checked
	}
	return s.Published
}

func renderCT(c *SettingsContext) htmltemplate.HTML {
	if c.Profile == nil {
		return ""
	}
	s := c.Profile.CTStatus()
	date := ""
	if stamp := ctAgeDate(s); !stamp.IsZero() {
		date = stamp.UTC().Format(time.RFC3339)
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
	RegisterSettingsSection(SettingsSection{ID: "ct", Title: "Certificate Transparency", TitleMsg: i18n.M("ct.title", "Certificate Transparency"), Group: SettingsGroupPrivacy, Order: 216, Render: renderCT, Action: ctAction,
		Live: func(p *profile.Profile) uint64 {
			if p == nil {
				return 0
			}
			s := p.CTStatus()
			v := uint64(ctAgeDate(s).UnixNano()) << 3
			if s.Busy {
				v |= 1
			}
			if s.Stale {
				v |= 2
			}
			if s.Failed {
				v |= 4
			}
			return v
		},
	})
}
