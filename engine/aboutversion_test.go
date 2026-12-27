package engine

import (
	"runtime"
	"strings"
	"testing"
	"time"

	"browser/dom"
	"browser/internal/buildinfo"
	"browser/netload"
	"browser/profile"
)

func withButton(name, value string) func(*dom.Node) bool {
	return func(form *dom.Node) bool {
		for _, el := range form.FormElements() {
			if el.GetAttr("name") == name && el.GetAttr("value") == value {
				return true
			}
		}
		return false
	}
}

// Only trusted form actions can check a release.
func TestAboutVersion(t *testing.T) {
	t.Parallel()
	prof := profile.OpenInMemory()
	tp := newTestPage(t, false, withProfile(prof))
	tp.load("about:version?op=check") // an old action URL does nothing
	txt := docText(tp)
	rev := netload.RevocationListInfo()
	for _, want := range []string{"Version", "Commit", "Built", runtime.Version(), runtime.GOOS + "/" + runtime.GOARCH, "Build tags",
		"Profile", "in memory", "JavaScript", "Content blocking", "HSTS preload", "built-in hosts", "Certificate revocation list", rev.BuildDate, "Check for updates now"} {
		if !strings.Contains(txt, want) {
			t.Errorf("about:version lacks %q:\n%s", want, txt)
		}
	}
	if prof.Releases().View().Revision != 0 {
		t.Error("typed URL started check")
	}
	if u := tp.url(); u != "about:version?op=check" && u != "about:version" {
		t.Fatalf("URL = %q", u)
	}

	tp.load("about:settings")
	if !strings.Contains(docText(tp), "Check for updates now") {
		t.Error("missing update check")
	}
}

// A build older than buildinfo.StaleAfter gets a quiet note, computed
// from its build date only.
func TestAboutVersionOldBuildNote(t *testing.T) {
	old := versionNow
	versionNow = func() time.Time { return time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC) }
	defer func() { versionNow = old }()
	tp := newTestPage(t, false, withProfile(profile.OpenInMemory()))
	tp.load("about:blank")
	const note = "This build is from 2026-05-01; a newer version may be available."
	for _, c := range []struct {
		date string
		want bool
	}{
		{"2026-05-01T08:00:00Z", true},
		{"2026-12-01T08:00:00Z", false},
		{"", false},
		{"garbage", false},
	} {
		html := tp.versionPageFor(buildinfo.Info{Version: "0.1.0", BuildDate: c.date, GOOS: runtime.GOOS, GOARCH: runtime.GOARCH})
		if got := strings.Contains(html, note); got != c.want {
			t.Errorf("build date %q: note shown %v, want %v", c.date, got, c.want)
		}
		if strings.Contains(html, "<dialog") || strings.Contains(html, "<script") {
			t.Errorf("build date %q: the note must be plain text", c.date)
		}
	}
}

// TestAboutVersionCopy: the Copy button puts the build and feature rows
// on the clipboard through the browser (no page script) and says so; a
// page load with op=copy copies nothing.
func TestAboutVersionCopy(t *testing.T) {
	pageClipboard.Lock()
	pageClipboard.text = "before"
	pageClipboard.Unlock()
	tp := newTestPage(t, false, withProfile(profile.OpenInMemory()))
	tp.load("about:version?op=copy")
	pageClipboard.Lock()
	clip := pageClipboard.text
	pageClipboard.Unlock()
	if clip != "before" {
		t.Fatalf("a page load copied: %q", clip)
	}
	ipAct(tp, formWith("op", "copy"), nil, "")
	tp.waitFor("copied", func(d *Doc) bool { return strings.Contains(toastTextIn(d), "Copied") })
	pageClipboard.Lock()
	clip = pageClipboard.text
	pageClipboard.Unlock()
	for _, want := range []string{"Version: ", "Go: " + runtime.Version(), "User agent: ", "JavaScript: ", "Certificate revocation list: "} {
		if !strings.Contains(clip, want) {
			t.Errorf("clipboard lacks %q:\n%s", want, clip)
		}
	}
	if strings.Contains(clip, "<") {
		t.Errorf("clipboard holds markup:\n%s", clip)
	}
}

func TestAboutVersionHardwareVideo(t *testing.T) {
	tp := newTestPage(t, false, withProfile(profile.OpenInMemory()))
	tp.load("about:blank")
	rowOf := func(b buildinfo.Info) string {
		_, text := tp.versionRender(b, true)
		for _, line := range strings.Split(text, "\n") {
			if v, ok := strings.CutPrefix(line, "Hardware video: "); ok {
				return v
			}
		}
		t.Fatalf("Hardware video row missing for %+v:\n%s", b, text)
		return ""
	}
	cases := []struct {
		name string
		info buildinfo.Info
		want string
	}{
		{"linux", buildinfo.Info{GOOS: "linux", GOARCH: "amd64"}, "VA-API (system libva)"},
		{"linux-novaapi", buildinfo.Info{GOOS: "linux", GOARCH: "amd64", Tags: []string{"novaapi"}}, "not in this build (novaapi): no H.264"},
		{"linux-novaapi-nogpu", buildinfo.Info{GOOS: "linux", GOARCH: "amd64", Tags: []string{"novaapi", "nogpu"}}, "not in this build (novaapi): no H.264"},
		{"linux-nogpu", buildinfo.Info{GOOS: "linux", GOARCH: "amd64", Tags: []string{"nogpu"}}, "not available"},
		{"darwin", buildinfo.Info{GOOS: "darwin", GOARCH: "arm64"}, "operating system codecs"},
		{"darwin-nogpu", buildinfo.Info{GOOS: "darwin", GOARCH: "arm64", Tags: []string{"nogpu"}}, "not available"},
		{"windows", buildinfo.Info{GOOS: "windows", GOARCH: "amd64"}, "operating system codecs"},
		{"windows-nogpu", buildinfo.Info{GOOS: "windows", GOARCH: "amd64", Tags: []string{"nogpu"}}, "not available"},
		{"android", buildinfo.Info{GOOS: "android", GOARCH: "arm64"}, "operating system codecs"},
		{"ios-default", buildinfo.Info{GOOS: "ios", GOARCH: "arm64"}, "not available"},
		{"unknown-os", buildinfo.Info{GOOS: "freebsd", GOARCH: "amd64"}, "not available"},
	}
	for _, tc := range cases {
		if got := rowOf(tc.info); got != tc.want {
			t.Errorf("%s: Hardware video = %q, want %q", tc.name, got, tc.want)
		}
	}
	SetIOSHardwareVideo(true)
	t.Cleanup(func() { SetIOSHardwareVideo(false) })
	if got := rowOf(buildinfo.Info{GOOS: "ios", GOARCH: "arm64"}); got != "VideoToolbox" {
		t.Errorf("ios-videotoolbox: Hardware video = %q, want %q", got, "VideoToolbox")
	}
	SetIOSHardwareVideo(false)
	if got := rowOf(buildinfo.Info{GOOS: "ios", GOARCH: "arm64"}); got != "not available" {
		t.Errorf("ios-reset: Hardware video = %q, want %q", got, "not available")
	}
}
