package engine

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"

	"browser/netload"
	"browser/profile"
)

func TestLocalDevicesEnforcement(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Cache-Control", "no-store")
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	prof := profile.OpenInMemory()
	defer prof.Close()
	p := NewPage(Config{Profile: prof})
	defer p.Close()
	ps := prof.PermissionPrefs()
	req := netload.Request{URL: u, Initiator: u, Dest: netload.DestImage}
	fetch := func(want error) {
		t.Helper()
		_, err := p.loader.Fetch(context.Background(), req)
		if !errors.Is(err, want) {
			t.Errorf("fetch: %v, want %v", err, want)
		}
	}
	fetch(nil)
	if err := ps.SetExtra("localDevicePermissions", []byte(`{"blockLocalDevices":["127.0.0.1"]}`)); err != nil {
		t.Fatal(err)
	}
	before := hits.Load()
	fetch(netload.ErrLocalNetworkAccess)
	req.Dest = netload.DestDocument
	fetch(netload.ErrLocalNetworkAccess)
	req.Dest = netload.DestIframe
	req.TopLevel = u
	req.Initiator = &url.URL{Scheme: "http", Host: "localhost"}
	fetch(netload.ErrLocalNetworkAccess)
	t.Logf("blocked setting: %d/3 requests reached loopback", hits.Load()-before)
	if hits.Load() != before {
		t.Error("local request reached server")
	}
	req.TopLevel = nil
	fetch(nil)
	req.Initiator = nil
	req.Dest = netload.DestDocument
	fetch(nil)
	req.Initiator = u
	req.Dest = netload.DestImage
	if err := SetBlockLocalDevices(ps, srv.URL, false); err != nil {
		t.Fatal(err)
	}
	fetch(nil)
	if err := SetBlockLocalDevices(ps, srv.URL, true); err != nil {
		t.Fatal(err)
	}
	fetch(netload.ErrLocalNetworkAccess)
}

func TestLocalDevicesPrivate(t *testing.T) {
	reg := profile.OpenInMemory()
	defer reg.Close()
	ps := reg.PermissionPrefs()
	set := func(s *profile.PrefStore, site string, b bool) {
		t.Helper()
		if err := SetBlockLocalDevices(s, site, b); err != nil {
			t.Fatal(err)
		}
	}
	set(ps, "https://www.example.org./path", true)
	priv := profile.OpenPrivate(reg.Prefs().Get(), nil)
	defer priv.Close()
	priv.LinkRegular(reg)
	pp := priv.PermissionPrefs()
	set(pp, "private.test", true)
	set(ps, "regular.test", true)
	if !BlockLocalDevices(ps, "sub.example.org") || BlockLocalDevices(pp, "example.org") || BlockLocalDevices(pp, "regular.test") || BlockLocalDevices(ps, "private.test") || !BlockLocalDevices(pp, "private.test") {
		t.Fatal("permission crossed profiles or was overwritten")
	}
	if err := SetMediaPermission(ps, "https://example.org", PermissionCamera, profile.ToggleBlock); err != nil {
		t.Fatal(err)
	}
	if !BlockLocalDevices(ps, "regular.test") {
		t.Fatal("lost restriction on media change")
	}
	set(ps, "example.org", false)
	if BlockLocalDevices(ps, "example.org") || MediaPermission(ps, "https://example.org", PermissionCamera) != profile.ToggleBlock {
		t.Fatal("reset affected another permission")
	}
}

func TestLocalDevicesBounds(t *testing.T) {
	ps := profile.NewMemoryPrefs(profile.Prefs{})
	for _, site := range []string{"", "file:///x", "https://a@b.test"} {
		if SetBlockLocalDevices(ps, site, true) == nil {
			t.Errorf("accepted %q", site)
		}
	}
	for i := range maxLocalDeviceSites {
		if err := SetBlockLocalDevices(ps, fmt.Sprintf("site%d.test", i), true); err != nil {
			t.Fatal(err)
		}
	}
	if SetBlockLocalDevices(ps, "another.test", true) == nil || !BlockLocalDevices(ps, "site0.test") {
		t.Fatal("overflow should preserve existing restrictions")
	}
}

func TestLocalDevicesServiceWorker(t *testing.T) {
	port, _, _ := swTestServer(t, `
addEventListener("activate", e => e.waitUntil(clients.claim()));
addEventListener("fetch", e => {
  e.respondWith(fetch("/style.css", {cache:"no-store"}).then(
    () => "allowed", () => "blocked"
  ).then(result => new Response("<title>" + result + "</title>",
    {headers: {"Content-Type":"text/html"}})));
});`)
	prof := profile.OpenInMemory()
	t.Cleanup(func() { prof.Close() })
	tp := newWebPage(t, func(c *Config) { c.Profile = prof })
	base := "http://127.0.0.1:" + port
	tp.load(base + "/app.html")
	swWaitLog(tp, "sw ready", 1)
	// Browser navigation reaches the worker. Its own fetch must use
	// the current site restriction even if it is already running.
	for _, want := range []string{"allowed", "blocked"} {
		if err := SetBlockLocalDevices(prof.PermissionPrefs(), base, want == "blocked"); err != nil {
			t.Fatal(err)
		}
		tp.load(base + "/" + want)
		if got := evalJS(tp, "document.title"); got != `"`+want+`"` {
			t.Fatalf("worker fetch: got %s, want %s", got, want)
		}
	}
}
