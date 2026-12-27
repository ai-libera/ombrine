package engine

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"browser/internal/updates"
	"browser/profile"
)

func TestReleaseControls(t *testing.T) {
	t.Parallel()
	prof := profile.OpenInMemory()
	tp := newTestPage(t, false, withProfile(prof))
	for _, u := range []string{"about:settings", "about:version?op=check", "about:welcome"} {
		tp.load(u)
		want := "Check for updates now"
		if u == "about:welcome" {
			want = "Turn off weekly checks"
		}
		if !strings.Contains(docText(tp), want) {
			t.Errorf("%s missing %s", u, want)
		}
	}

	ipAct(tp, withButton("op", "weekly-off"), nil, "op=weekly-off")
	if profile.Weekly(prof.Prefs()) {
		t.Fatal("weekly still on")
	}
	for _, name := range []string{"strict", "balanced", "permissive"} {
		if err := ApplyPosture(prof.Prefs(), name); err != nil {
			t.Fatal(err)
		}
		if profile.Weekly(prof.Prefs()) {
			t.Fatal("posture overrode opt-out")
		}
	}
}

func TestManualReleaseCheck(t *testing.T) {
	t.Parallel()
	prof := profile.OpenInMemory()
	_ = prof.SetWeekly(false)
	ft := &sdnsFailTransport{}
	l := prof.NewLoader()
	l.Client = &http.Client{Transport: ft}
	tp := newTestPage(t, false, withProfile(prof), func(c *Config) { c.Loader = l })
	for i, u := range []string{"about:settings?section=about&release=check", "about:version?release=check"} {
		tp.load(u)
		if ft.n.Load() != int64(i) {
			t.Fatal("typed URL started check")
		}
		ipAct(tp, withButton("release", "check"), nil, "release=check")
		until := time.Now().Add(5 * time.Second)
		for prof.Releases().View().Busy && time.Now().Before(until) {
			time.Sleep(time.Millisecond)
		}
		if ft.n.Load() != int64(i+1) || !prof.Releases().View().Failed {
			t.Fatal("expected one failed request", ft.n.Load())
		}
	}
}

func TestReleaseNotice(t *testing.T) {
	t.Parallel()
	m := &updates.Manifest{Latest: "1.2.3", Minimum: "1.2.0", Download: updates.Download,
		Releases: []updates.Release{{Version: "1.2.3", Advisories: []updates.Advisory{{ID: "OM-1", Severity: "high", From: "1.0.0", Text: "A page could freeze <Ombrine>."}}}},
		Files:    []updates.File{{Name: "package.zip", SHA256: strings.Repeat("a", 64), Size: 456}}}
	v := profile.ReleaseView{Manifest: m, Show: true, Checked: true, Match: "package.zip"}
	html := string(renderRelease(v, true, "", "1.2.0", false))
	for _, want := range []string{"A security update is available: 1.2.3", "High", "OM-1", "freeze &lt;Ombrine&gt;", "href=\"" + updates.Download + "\"", "Show checksums", m.Files[0].SHA256, "Matches package.zip (version 1.2.3)."} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %s in %s", want, html)
		}
	}
	privHTML := string(renderRelease(v, true, "", "1.2.0", true))
	if !strings.Contains(privHTML, "Update checks are disabled in private windows.") || strings.Contains(privHTML, "OM-1") {
		t.Errorf("private renderRelease leaked or lacked notice: %s", privHTML)
	}
}

func TestPrivateWindowReleaseCheckBlocked(t *testing.T) {
	t.Parallel()
	reg, err := profile.Open(profile.Options{Dir: t.TempDir(), CacheBytes: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer reg.Close()

	linked := profile.OpenPrivate(reg.Prefs().Get(), reg.Prefs().Sites())
	linked.LinkRegular(reg)
	defer linked.Close()

	standalone := profile.OpenPrivate(profile.DefaultPrefs(), nil)
	defer standalone.Close()

	for name, priv := range map[string]*profile.Profile{"linked": linked, "standalone": standalone} {
		t.Run(name, func(t *testing.T) {
			ft := &sdnsFailTransport{}
			l := priv.NewLoader()
			l.Client = &http.Client{Transport: ft}
			tp := newTestPage(t, false, withProfile(priv), func(c *Config) { c.Loader = l })
			for _, u := range []string{"about:settings", "about:version"} {
				tp.load(u)
				if !strings.Contains(docText(tp), "Update checks are disabled in private windows.") {
					t.Errorf("%s %s missing private-window notice", name, u)
				}
				ipAct(tp, withButton("release", "check"), nil, "release=check")
				until := time.Now().Add(2 * time.Second)
				for (priv.Releases().View().Busy || reg.Releases().View().Busy) && time.Now().Before(until) {
					time.Sleep(time.Millisecond)
				}
				if ft.n.Load() != 0 {
					t.Fatalf("%s %s started %d update requests from private window", name, u, ft.n.Load())
				}
				if got := reg.Prefs().Extra("releaseRecord"); len(got) != 0 {
					t.Fatalf("%s %s wrote releaseRecord to regular profile: %s", name, u, got)
				}
				if got := priv.Prefs().Extra("releaseRecord"); len(got) != 0 {
					t.Fatalf("%s %s wrote releaseRecord to private profile: %s", name, u, got)
				}
			}
			// about:version in a private window must not write weekly preference to regular profile.
			tp.load("about:version")
			ipAct(tp, withButton("release", "check"), map[string]string{"release": "off"}, "")
			if !profile.Weekly(reg.Prefs()) {
				t.Fatalf("%s about:version release=off modified regular profile", name)
			}
			// Welcome page in a private window must not write weekly preference to regular profile.
			tp.load("about:welcome")
			ipAct(tp, withButton("op", "weekly-off"), nil, "op=weekly-off")
			if !profile.Weekly(reg.Prefs()) {
				t.Fatalf("%s about:welcome weekly-off modified regular profile", name)
			}
		})
	}
}
