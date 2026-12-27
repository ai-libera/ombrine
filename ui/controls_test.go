package ui

import (
	"net/url"
	"testing"

	"browser/profile"
)

func TestControlsAppPhone(t *testing.T) {
	prof := profile.OpenInMemory()
	t.Cleanup(func() { prof.Close() })
	h := startTouch(t, 800, 1600, 2, true, Config{Profile: prof})
	h.call(func() {
		b := h.b
		found := false
		for _, it := range b.phoneMenuItems() {
			if it.id == "allowselection" && it.act != nil && !it.disabled {
				found = true
				it.act()
			}
		}
		if !found {
			t.Error("phone selection command unavailable")
		}
		b.pop.tab, b.pop.url = b.cur(), "https://example.org/"
		for _, it := range b.siteInfoItems() {
			if it.id == "controls" {
				if it.hint == "" {
					t.Error("missing status")
				}
				u, _ := url.Parse(b.pop.url)
				if it.on || it.act == nil {
					t.Error("expected available, default-off toggle")
					return
				}
				it.act()
				if !prof.Prefs().For(u).ProtectControls {
					t.Error("toggle did not enable protection")
				}
				for _, updated := range b.siteInfoItems() {
					if updated.id == it.id && updated.on && updated.hint != it.hint {
						updated.act()
						if prof.Prefs().For(u).ProtectControls {
							t.Error("toggle did not disable protection")
						}
						return
					}
				}
				t.Error("missing enabled status")
				return
			}
		}
		t.Error("missing site toggle")
	})
}
