package ui

import (
	"fmt"
	"strings"
	"testing"

	"browser/profile"
)

func TestSiteLeaveProfiles(t *testing.T) {
	p := profile.OpenInMemory()
	defer p.Close()
	a := &app{prof: p}
	b := &Browser{prof: p, app: a}
	x, y, z := &tab{}, &tab{}, &tab{priv: true}
	const site = "example.com"
	b.setClearOnLeave(x, site, true)
	priv := a.acquirePrivate()
	defer a.releasePrivate(priv)
	b.privTabs.prof = priv
	if !b.clearOnLeave(y, site) || b.clearOnLeave(z, site) {
		t.Fatal("private session inherited regular decision")
	}
	b.setClearOnLeave(z, site, true)
	b.setClearOnLeave(x, site, false)
	if b.clearOnLeave(x, site) || !b.clearOnLeave(z, site) {
		t.Fatal("linked settings crossed profiles")
	}
	b.setClearOnLeave(x, site, true)
	work, err := p.Containers().Open("work")
	if err != nil {
		t.Fatal(err)
	}
	for _, pr := range []*profile.Profile{p, priv, work} {
		if err := pr.LocalStorage("https://a.example.com").Set("id", "1"); err != nil {
			t.Fatal(err)
		}
	}
	v := &a.visits
	v.commit(x, 0, p, "https://a.example.com")
	v.commit(y, 0, p, "http://example.com:8080")
	v.commit(z, 0, priv, "https://example.com")
	v.commit(x, 0, p, "https://b.example.com")
	v.close(y)
	check := func(pr *profile.Profile, want int) {
		t.Helper()
		if got := pr.LocalStorage("https://a.example.com").Len(); got != want {
			t.Fatalf("storage entries %d want %d", got, want)
		}
	}
	check(p, 1)
	v.close(z)
	check(priv, 0)
	check(p, 1)
	v.close(x)
	check(p, 0)
	check(work, 1)
	if len(v.counts) != 0 {
		t.Fatal("retained closed visits")
	}
}

func TestSiteLeaveBounds(t *testing.T) {
	p := profile.OpenInMemory()
	defer p.Close()
	b, x := &Browser{prof: p}, &tab{}
	for _, bad := range []string{"", "https://example.com", "www.example.com", strings.Repeat("x", 256)} {
		b.setClearOnLeave(x, bad, true)
	}
	if len(leaveSites(p)) != 0 {
		t.Fatal("accepted invalid key")
	}
	for i := 0; i <= maxLeaveSites; i++ {
		b.setClearOnLeave(x, fmt.Sprintf("s%d.test", i), true)
	}
	if len(leaveSites(p)) != maxLeaveSites || !b.clearOnLeave(x, "s0.test") || b.clearOnLeave(x, fmt.Sprintf("s%d.test", maxLeaveSites)) {
		t.Fatal("list limit")
	}
	b.setClearOnLeave(x, "s0.test", false)
	if b.clearOnLeave(x, "s0.test") {
		t.Fatal("could not disable at limit")
	}
}
