package engine

import (
	"strings"
	"testing"

	"browser/profile"
	"browser/rtc"
	"browser/rtc/pc"
)

func TestLocalDevicesRTC(t *testing.T) {
	SetRTCNet(pc.SystemNet())
	t.Cleanup(func() { SetRTCNet(nil) })
	child := newServer(t, map[string]string{"/": "<body>child"})
	frameURL := strings.Replace(child.URL, "127.0.0.1", "localhost", 1)
	top := newServer(t, map[string]string{"/": `<iframe id=f src="` + frameURL + `/"></iframe>`})
	reg := profile.OpenInMemory()
	t.Cleanup(func() { reg.Close() })
	priv := profile.OpenPrivate(reg.Prefs().Get(), nil)
	priv.LinkRegular(reg)
	t.Cleanup(func() { priv.Close() })
	cp := newTestPage(t, false, func(c *Config) { c.Profile = priv })
	cp.load(top.URL + "/")
	var page, frame *pc.Env
	cp.do(func(d *Doc) {
		page = webHost{d.ds.h}.RTCEnv()
		if f := docAt(d, "f"); f != nil && f.url.Hostname() == "localhost" {
			frame = webHost{f.h}.RTCEnv()
		}
	})
	if page == nil || frame == nil {
		t.Fatal("expected secure loopback page and cross-site frame")
	}
	set := func(p *profile.Profile, site string, block bool) {
		t.Helper()
		if err := SetBlockLocalDevices(p.PermissionPrefs(), site, block); err != nil {
			t.Fatal(err)
		}
	}
	check := func(env *pc.Env, restricted bool) {
		t.Helper()
		p := env.Policy()
		if p.DisableMDNS != restricted {
			t.Errorf("DisableMDNS = %v, restricted = %v", p.DisableMDNS, restricted)
		}
		if p.AllowLoopback == restricted {
			t.Errorf("AllowLoopback = %v, restricted = %v", p.AllowLoopback, restricted)
		}
		count := 0
		for _, kind := range []string{"stun", "turn", "candidate"} {
			for _, host := range []string{"192.168.1.1", "127.0.0.1", "::1", "169.254.1.1", "fe80::1", "fd00::1", "::ffff:10.1.2.3", "100.64.0.1", "64:ff9b::c0a8:101", "12345678-1234-4123-8123-123456789abc.local"} {
				if p.Blocked(host, 3478, kind) != restricted {
					count++
				}
			}
			if !p.Blocked("169.254.169.254", 3478, kind) || p.Blocked("203.0.113.1", 3478, kind) {
				t.Errorf("unexpected metadata or public address policy for %s", kind)
			}
		}
		if count != 0 {
			t.Errorf("%d/30 local destinations misclassified, restricted = %v", count, restricted)
		}
		if !p.Blocked("203.0.113.1", 25, "turn") {
			t.Error("lost bad-port policy")
		}
	}
	set(reg, top.URL, true)
	check(page, false)
	set(priv, top.URL, true)
	check(page, true)
	check(frame, true)
	set(priv, top.URL, false)
	set(priv, frameURL, true)
	check(page, false)
	check(frame, true)
	set(priv, frameURL, false)
	check(frame, false)

	prefs := rtc.DefaultPrefs()
	prefs.IPHandling = rtc.IPHandlingDisableNonProxiedUDP
	if err := priv.Prefs().SetExtra(rtc.PrefsKey, prefs.Marshal()); err != nil {
		t.Fatal(err)
	}
	set(priv, top.URL, true)
	p := frame.Policy()
	if p.IPHandling != rtc.ProxiedOnly || !p.Blocked("ice.example", 3478, "turn") || p.Blocked("203.0.113.1", 3478, "turn") {
		t.Error("proxy-only TURN must use an address we can check")
	}
}
