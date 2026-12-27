package engine

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"browser/contentblock"
	"browser/profile"
)

func TestMeteredSetting(t *testing.T) {
	prof := profile.OpenInMemory()
	s, cancel := contentblock.NewForProfile(prof, nil)
	defer s.Close()
	defer cancel()
	c := &SettingsContext{Profile: prof, Prefs: prof.Prefs(), ContentBlocker: s}
	section := settingsReg.sections["content-blocking"]
	for i, on := range []bool{false, true, false} {
		if i != 0 {
			form := url.Values{"on": {"on"}, "list": {"easylist"}}
			if on {
				form.Set("metered", "on")
			}
			section.Action(c, form)
		}
		html := string(section.Render(c))
		if s.Policy().RefreshMetered != on || !strings.Contains(html, `name="metered"`) ||
			strings.Contains(html, `name="metered" checked`) != on {
			t.Fatalf("metered setting did not reflect %v", on)
		}
	}
}

func TestMeteredHelp(t *testing.T) {
	t.Parallel()
	prof := profile.OpenInMemory()
	s, cancel := contentblock.NewForProfile(prof, nil)
	defer s.Close()
	defer cancel()
	c := &SettingsContext{Profile: prof, Prefs: prof.Prefs(), ContentBlocker: s}
	html := string(renderContentBlocking(c))
	pass := settingsPass{terms: settingsSearchTerms("cellular mobile data")}
	if _, n := pass.run(html); n == 0 {
		t.Error("mobile data search missed list updates")
	}
	for _, phrase := range []string{"Missing lists", "Update now"} {
		if !strings.Contains(html, phrase) {
			t.Errorf("missing list setting help or keyword %q", phrase)
		}
	}
}

func TestMeteredListState(t *testing.T) {
	t.Parallel()
	now := time.Now()
	l := contentblock.ListStatus{Enabled: true, Stored: true, Deferred: true, NextUpdate: now.Add(-time.Hour)}
	for _, message := range []string{"", "HTTP 503"} {
		l.Error = message
		detail, status, errText, _ := cbListState(contentblock.Status{Enabled: true}, l, now)
		if !strings.Contains(detail, "unmetered") || strings.Contains(detail+errText, "soon") || status == "Up to date" {
			t.Errorf("filter list: %q, %q, %q", detail, status, errText)
		}
		detail, _, _, _ = threatListState("profile", l, contentblock.ThreatListStats{}, now)
		if !strings.Contains(detail, "unmetered") {
			t.Errorf("threat list: %q", detail)
		}
	}
}
