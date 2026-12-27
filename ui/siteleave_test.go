package ui

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"browser/profile"
)

func TestSiteLeaveLifecycle(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "sid", Value: "1", Path: "/"})
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<title>visited</title>"))
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	p := profile.OpenInMemory()
	defer p.Close()
	if err := p.PermissionPrefs().SetExtra("clearOnLeave", []byte(`["127.0.0.1"]`)); err != nil {
		t.Fatal(err)
	}
	h := startTabs(t, Config{Profile: p}, false)
	defer h.stop()
	b := h.b
	visit := func() *tab {
		var x *tab
		h.on(func() { x = b.newTab(srv.URL) })
		h.waitFor("visit", func() bool { return x.title == "visited" && !x.loading })
		return x
	}
	check := func(stage string, want int) {
		got := len(p.Cookies().Cookies(u))
		t.Logf("%s cookies=%d", stage, got)
		if got != want {
			t.Errorf("%s want %d", stage, want)
		}
	}
	closeTab := func(x *tab) {
		h.on(func() { b.closeTab(b.tabIndex(x)) })
		if !b.waitPagesClosed(5 * time.Second) {
			t.Fatal("close timeout")
		}
	}
	x, y := visit(), visit()
	closeTab(y)
	check("one remaining", 1)
	h.on(func() { x.page.Navigate("about:blank") })
	h.waitFor("left", func() bool { return x.url == "about:blank" && !x.loading })
	check("navigate away", 0)
	closeTab(visit())
	check("last close", 0)
	visit()
	h.stop()
	check("shutdown", 0)
}

// A background session tab holds its site even before its first load.
func TestSiteLeaveWindows(t *testing.T) {
	p := profile.OpenInMemory()
	defer p.Close()
	h := startTabs(t, Config{Profile: p}, true)
	defer h.stop()
	const raw = "https://a.example.com/"
	u, _ := url.Parse(raw)
	var other *Browser
	var x, y *tab
	h.on(func() {
		x = h.b.newRestoredTab(profile.SessionTab{URL: raw}, 1)
		h.b.setClearOnLeave(x, profile.SiteKey(u), true)
		other, _ = h.b.openWindow(nil, nil)
	})
	if other == nil {
		t.Fatal("no second window")
	}
	tabsOnUI(t, other, func() {
		y = other.newRestoredTab(profile.SessionTab{URL: "http://b.example.com/"}, 1)
	})
	p.Cookies().SetCookies(u, []*http.Cookie{{Name: "sid", Value: "1", Path: "/"}})
	h.on(func() { h.b.closeTab(h.b.tabIndex(x)) })
	if !h.b.waitPagesClosed(5*time.Second) || len(p.Cookies().Cookies(u)) != 1 {
		t.Fatal("second window still has a tab")
	}
	tabsOnUI(t, other, func() { other.closeTab(other.tabIndex(y)) })
	if !other.waitPagesClosed(5*time.Second) || len(p.Cookies().Cookies(u)) != 0 {
		t.Fatal("last restored tab did not clear cookies")
	}
}
