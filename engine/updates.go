package engine

import (
	"bytes"
	htmltemplate "html/template"
	"net/url"

	"browser/internal/buildinfo"
	"browser/internal/i18n"
	"browser/internal/updates"
	"browser/profile"
)

func releaseRevision(p *profile.Profile) uint64 {
	if p == nil || p.Private() {
		return 0
	}
	return p.Releases().View().Revision
}

func (p *Page) releaseAction(q url.Values, allowSettingsPref bool) string {
	prof := p.cfg.Profile
	if prof == nil {
		return ""
	}
	if prof.Private() {
		// Private windows never check for updates, verify files or write
		// update bookkeeping. Only about:settings (which displays and edits
		// the regular settings in a linked private window) may toggle the
		// weekly preference; about:version never writes state from private.
		if allowSettingsPref {
			switch q.Get("release") {
			case "off", "weekly":
				if target := settingsProfile(prof); target != nil {
					if err := target.SetWeekly(q.Get("release") == "weekly"); err != nil {
						return i18n.T("updates.error", "Update check failed.")
					}
				}
			}
		}
		return ""
	}
	c := prof.Releases()
	switch q.Get("release") {
	case "check":
		prof.CheckRelease(p.cfg.Loader, false)
	case "cancel":
		c.Cancel()
	case "files":
		c.ToggleFiles()
	case "verify":
		if p.cfg.PickRelease != nil && c.View().Manifest != nil {
			p.cfg.PickRelease(c.VerifyFile)
		}
	case "off", "weekly":
		if err := prof.SetWeekly(q.Get("release") == "weekly"); err != nil {
			return i18n.T("updates.error", "Update check failed.")
		}
	}
	return ""
}

func releaseControls(prof *profile.Profile, hidden htmltemplate.HTML, private bool) htmltemplate.HTML {
	if prof == nil {
		return ""
	}
	if private {
		return renderRelease(profile.ReleaseView{}, profile.Weekly(prof.Prefs()), hidden, buildinfo.Build().Version, true)
	}
	return renderRelease(prof.Releases().View(), profile.Weekly(prof.Prefs()), hidden, buildinfo.Build().Version, false)
}

func renderRelease(v profile.ReleaseView, weekly bool, hidden htmltemplate.HTML, version string, private bool) htmltemplate.HTML {
	action := htmltemplate.URL("about:version")
	if hidden != "" {
		action = "about:settings"
	}
	var msg string
	var list []updates.Advisory
	newer := false
	switch {
	case private:
		msg = i18n.T("updates.private", "Update checks are disabled in private windows.")
	case v.Busy:
		msg = i18n.T("updates.busy", "Checking…")
	case v.Failed:
		msg = i18n.T("updates.error", "Update check failed.")
	case v.Manifest != nil:
		m := v.Manifest
		status, advisories := m.Compare(version)
		switch status {
		case updates.Current:
			msg = i18n.T("updates.current", "Ombrine is up to date")
		case updates.Newer:
			msg = i18n.T("updates.new", "A newer version is available: {v}", "v", m.Latest)
			newer = true
		case updates.Security:
			msg = i18n.T("updates.security", "A security update is available: {v}", "v", m.Latest)
			newer = true
			list = advisories
			if len(list) == 0 {
				msg += " " + i18n.T("updates.minimum", "Versions before {v} are unsafe.", "v", m.Minimum)
			}
		case updates.Unknown:
			msg = i18n.T("updates.dev", "Development build. Latest release: {v}", "v", m.Latest)
		}
	}
	var b bytes.Buffer
	err := releaseTemplate.Execute(&b, map[string]any{
		"V": v, "Weekly": weekly, "Action": action, "Hidden": hidden,
		"Message": msg, "List": list, "Newer": newer, "Private": private,
		"PrefDisabled": private && hidden == "",
	})
	if err != nil {
		return ""
	}
	return htmltemplate.HTML(b.String())
}

var releaseTemplate = htmltemplate.Must(htmltemplate.New("release").Funcs(i18n.Funcs()).Parse(`
<div class="opt" data-keywords="update security checksum sha256"><div class="lab" style="min-width:0;overflow-wrap:anywhere">
<form method="post" action="{{.Action}}" class="copy" data-apply="change">{{.Hidden}}<label>{{T "updates.auto" "Check for security updates automatically"}}
<select name="release"{{if .PrefDisabled}} disabled{{end}}><option value="off"{{if not .Weekly}} selected{{end}}>{{T "common.off" "Off"}}</option><option value="weekly"{{if .Weekly}} selected{{end}}>{{T "updates.weekly" "Weekly"}}</option></select></label></form>
<form method="post" action="{{.Action}}" class="copy">{{.Hidden}}<input type="hidden" name="op" value="release">
{{if .V.Busy}}<button name="release" value="cancel">{{T "common.cancel" "Cancel"}}</button>{{else}}
<button name="release" value="check" style="white-space:normal;max-width:100%"{{if .Private}} disabled{{end}}>{{T "updates.check" "Check for updates now"}}</button>{{end}}
<p role="status">{{.Message}}</p>
{{range .List}}<p><b>{{.ID}} · {{T "updates.severity" "{s, select, critical {Critical} high {High} moderate {Moderate} other {Low}}" "s" .Severity}}</b> — {{.Text}}</p>{{end}}
{{if .Newer}}<p><a class="btn" href="{{.V.Manifest.Download}}" style="display:inline-block;padding:6px;border:1px solid currentColor;border-radius:4px">{{T "updates.download" "Open download page"}}</a></p>{{end}}
{{if and (not .V.Busy) (not .Private)}}
<button name="release" value="verify" style="white-space:normal;max-width:100%"{{if not .V.Manifest}} disabled{{end}}>{{T "updates.verify" "Verify a downloaded file"}}</button>
{{if .V.Manifest}}
<button name="release" value="files" style="white-space:normal;max-width:100%">{{T "updates.show" "Show checksums"}}</button>
{{if .V.Checked}}<p role="status">{{if .V.ReadError}}{{T "updates.read" "Could not read the file."}}{{else if .V.Match}}{{T "updates.match" "Matches {name} (version {v})." "name" .V.Match "v" .V.Manifest.Latest}}{{else}}{{T "updates.mismatch" "No match for version {v}. Do not use this file." "v" .V.Manifest.Latest}}{{end}}</p>{{end}}
{{if .V.Show}}<div style="word-break:break-all">SHA-256 · {{.V.Manifest.Latest}}{{range .V.Manifest.Files}}<p>{{.Name}} ({{.Size}} B)<br>{{.SHA256}}</p>{{end}}</div>{{end}}
{{end}}{{end}}</form></div></div>`))
