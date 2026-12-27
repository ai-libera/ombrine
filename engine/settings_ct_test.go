package engine

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"browser/profile"
)

func TestCTConsent(t *testing.T) {
	t.Parallel()
	p := profile.OpenInMemory()
	defer p.Close()
	c := &SettingsContext{Profile: p, section: "ct"}
	render := func() string { return string(renderCT(c)) }
	if h := render(); strings.Contains(h, "checked") || strings.Contains(h, "download") {
		t.Fatal(h)
	}
	ctAction(c, url.Values{"op": {"mode"}, "ct": {"on"}})
	if h := render(); !strings.Contains(h, `class="modal"`) || !strings.Contains(h, `name="key"`) || strings.Contains(h, `value="download"`) {
		t.Fatal(h)
	}
	f := url.Values{"op": {"review"}, "list": {"https://example.test/list"}}
	ctAction(c, f)
	if h := render(); !strings.Contains(h, `data-guard`) || !strings.Contains(h, `value="download"`) || !strings.Contains(h, "example.test/list") || !strings.Contains(h, `class="warn"`) || strings.Contains(h, `name="auto" checked`) {
		t.Fatal(h)
	}
	f.Set("sig", "https://example.test/sig")
	if ctAction(c, f) == "" || strings.Contains(render(), `value="download"`) {
		t.Fatal("missing key")
	}
	if s := p.CTStatus(); s.Busy || s.List != "" {
		t.Fatal("premature consent")
	}
}

func TestCTStaleSettings(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	c := &SettingsContext{section: "ct"}
	err := ctSettings.Execute(&b, map[string]any{"C": c, "S": profile.CTStatus{CTProvider: profile.CTProvider{List: "https://example.test/list"}, Stale: true}})
	if err != nil || !strings.Contains(b.String(), `class="warn"`) || !strings.Contains(b.String(), `value="refresh"`) {
		t.Fatal(err, b.String())
	}
}

func TestCTAgeSource(t *testing.T) {
	t.Parallel()
	s := profile.CTStatus{CTProvider: profile.CTProvider{List: "https://example.test/list"}, Checked: time.Unix(100, 0)}
	for _, label := range []string{"Age from last verified download", "Age from list publication"} {
		var b strings.Builder
		date := ctAgeDate(s).UTC().Format(time.RFC3339)
		err := ctSettings.Execute(&b, map[string]any{"C": &SettingsContext{section: "ct"}, "S": s, "Date": date})
		if err != nil || !strings.Contains(b.String(), label+" · "+date) {
			t.Fatal(err, b.String())
		}
		s.Published = time.Unix(50, 0)
	}
}
