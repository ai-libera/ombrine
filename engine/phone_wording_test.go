package engine

import (
	"strings"
	"testing"

	"browser/profile"
)

// Phone-specific wording on internal pages (about:welcome, about:settings,
// about:inspect): phones point users to the ⋮ menu and the address-bar JS
// indicator, while desktop keeps the toolbar JavaScript button wording.

func withPhoneUI(on bool) func(*Config) {
	return func(c *Config) { c.PhoneUI = on }
}

func TestPhoneWordingWelcomePage(t *testing.T) {
	t.Parallel()
	prof := welcomeGUIProfile()
	tp := newTestPage(t, false, withProfile(prof), withPhoneUI(true))
	tp.load("about:welcome")
	var text string
	tp.do(func(d *Doc) { text = d.Document().Body().TextContent() })
	for _, want := range []string{"⋮ menu", "JavaScript in the ⋮ menu", "Reading the indicator", "JS indicator"} {
		if !strings.Contains(text, want) {
			t.Errorf("phone about:welcome lacks %q", want)
		}
	}
	for _, bad := range []string{"with the JavaScript button", "JavaScript button and pin", "Click the pin"} {
		if strings.Contains(text, bad) {
			t.Errorf("phone about:welcome still contains desktop text %q", bad)
		}
	}

	// Desktop keeps the JavaScript button wording
	tpDesk := newTestPage(t, false, withProfile(prof), withPhoneUI(false))
	tpDesk.load("about:welcome")
	var deskText string
	tpDesk.do(func(d *Doc) { deskText = d.Document().Body().TextContent() })
	if !strings.Contains(deskText, "JavaScript button and pin") {
		t.Errorf("desktop about:welcome lost toolbar JavaScript button text")
	}
}

func TestPhoneWordingSettingsPage(t *testing.T) {
	t.Parallel()
	prof := profile.OpenInMemory()
	// Empty remembered sites
	tp := newTestPage(t, false, withProfile(prof), withPhoneUI(true))
	tp.load("about:settings")
	var text string
	tp.do(func(d *Doc) { text = d.Document().Body().TextContent() })
	for _, want := range []string{"Choose per site in the ⋮ menu", "open the ⋮ menu, tap JavaScript"} {
		if !strings.Contains(text, want) {
			t.Errorf("phone about:settings lacks %q", want)
		}
	}
	for _, bad := range []string{"JS button right of the address bar", "allow a site with the JavaScript button"} {
		if strings.Contains(text, bad) {
			t.Errorf("phone about:settings still contains desktop text %q", bad)
		}
	}

	// With a remembered site
	if err := prof.Prefs().SetSiteJSTier("example.com", profile.JSBlocked); err != nil {
		t.Fatal(err)
	}
	tp2 := newTestPage(t, false, withProfile(prof), withPhoneUI(true))
	tp2.load("about:settings")
	tp2.do(func(d *Doc) { text = d.Document().Body().TextContent() })
	if !strings.Contains(text, "Sites remembered from the ⋮ menu") {
		t.Errorf("phone about:settings with remembered site lacks phone text")
	}
	if strings.Contains(text, "Sites pinned with the JavaScript button") {
		t.Errorf("phone about:settings with remembered site still mentions pinning with JS button")
	}

	// Desktop keeps desktop wording
	tpDesk := newTestPage(t, false, withProfile(prof), withPhoneUI(false))
	tpDesk.load("about:settings")
	tpDesk.do(func(d *Doc) { text = d.Document().Body().TextContent() })
	if !strings.Contains(text, "JS button right of the address bar") || !strings.Contains(text, "Sites pinned with the JavaScript button") {
		t.Errorf("desktop about:settings lost desktop JS button wording")
	}
}

func TestPhoneWordingInspectPage(t *testing.T) {
	t.Parallel()
	// Inspected page with JavaScript disabled
	s := newServer(t, map[string]string{"/p": `<title>NoJS</title><p>x</p>`})
	target := newTestPage(t, false)
	target.load(s.URL + "/p")
	host := fakeInspectHost{"1": &fakeInspect{page: target.Page}}

	tp := newTestPage(t, false, func(c *Config) {
		c.Inspect = host
		c.PhoneUI = true
	})
	tp.load("about:inspect?tab=1")
	waitText(t, tp, "snapshot", "JavaScript is off for this site")
	text := docText(tp)
	if !strings.Contains(text, "Turn it on in the ⋮ menu to run code here.") {
		t.Errorf("phone about:inspect lacks phone JS-off hint; got %q", text)
	}
	if strings.Contains(text, "JavaScript button in the toolbar") {
		t.Errorf("phone about:inspect still mentions toolbar JS button")
	}

	tpDesk := newTestPage(t, false, func(c *Config) {
		c.Inspect = host
		c.PhoneUI = false
	})
	tpDesk.load("about:inspect?tab=1")
	waitText(t, tpDesk, "snapshot", "JavaScript is off for this site")
	text = docText(tpDesk)
	if !strings.Contains(text, "JavaScript button in the toolbar") {
		t.Errorf("desktop about:inspect lost desktop JS-off hint")
	}
}
