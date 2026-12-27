package ui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"browser/engine"
	"browser/profile"
)

func TestSiteControls(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "<title>Controls</title>") }))
	defer srv.Close()
	for _, size := range [][2]int{{1280, 800}, {402, 850}, {360, 740}, {740, 360}} {
		w, h := size[0], size[1]
		t.Run(fmt.Sprintf("%dx%d", w, h), func(t *testing.T) {
			prof := profile.OpenInMemory()
			ps := prof.PermissionPrefs()
			if err := engine.SetNotificationPermission(ps, srv.URL, profile.ToggleBlock); err != nil {
				t.Fatal(err)
			}
			if err := engine.SetMediaPermission(ps, srv.URL, engine.PermissionCamera, profile.ToggleAllow); err != nil {
				t.Fatal(err)
			}
			win := startTouch(t, w, h, 1, w != 1280, Config{Home: srv.URL, Profile: prof})
			win.waitTitle("Controls")
			win.call(func() {
				b := win.b
				if b.phoneLayout() {
					b.openPopup(popupSiteInfo, true)
				} else {
					b.acc.kfocus = "sitecontrols"
					b.jsActivate("sitecontrols")
				}
			})
			win.browseShot(fmt.Sprintf("controls-%dx%d.png", w, h))
			win.call(func() {
				b := win.b
				items := b.popupItems()
				r, rows := b.popupRect(items)
				t.Logf("%d rows, bounds %v", len(rows), r)
				if r.Max.Y > b.uiH() || r.Max.X > b.uiW() {
					t.Error("popup exceeds window")
				}
				byID := map[string]popItem{}
				var first []string
				for i, it := range items {
					byID[it.id] = it
					if !it.focusable() {
						continue
					}
					if len(first) < 3 {
						first = append(first, it.id)
					}
					b.popupEnsureVisible(items, i)
					_, rs := b.popupRect(items)
					if rs[i].Min.Y < r.Min.Y || rs[i].Max.Y > r.Max.Y {
						t.Errorf("%s unreachable", it.id)
					}
				}
				if fmt.Sprint(first) != "[js cb leave]" {
					t.Errorf("first actions %v", first)
				}
				for _, id := range []string{"popups", "localdevices", "reset-camera", "reset-notifications", "js-remember"} {
					if byID[id].act == nil {
						t.Errorf("missing %s", id)
						continue
					}
					if id == "localdevices" {
						byID[id].act()
						if !engine.BlockLocalDevices(ps, "127.0.0.1") {
							t.Error("network choice not stored")
						}
						b.localDeviceItem("127.0.0.1").act()
					}
					if id == "popups" {
						for _, want := range []profile.Toggle{profile.ToggleBlock, profile.ToggleAllow, profile.ToggleDefault} {
							b.popupChoice(prof.Prefs(), "127.0.0.1").act()
							if got, _ := prof.Prefs().Site("127.0.0.1"); got.Popups != want {
								t.Errorf("popup choice %q want %q", got.Popups, want)
							}
						}
					}
					if id == "reset-camera" {
						byID[id].act()
						if engine.MediaPermission(ps, srv.URL, engine.PermissionCamera) != profile.ToggleDefault || engine.NotificationPermission(ps, srv.URL) != profile.ToggleBlock {
							t.Error("reset affected wrong grants")
						}
					}
				}
			})
		})
	}
}

func TestSiteControlsMigration(t *testing.T) {
	dir := t.TempDir()
	const site = "example.org"
	const legacy = `{"version":1,"sites":{"https://www.example.org":{"popups":"allow","javaScript":"block","contentBlocking":"block"}}}`
	if err := os.WriteFile(filepath.Join(dir, "prefs.json"), []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		p, err := profile.Open(profile.Options{Dir: dir, CacheBytes: -1})
		if err != nil {
			t.Fatal(err)
		}
		b := Browser{prof: p}
		x := new(tab)
		ps := p.PermissionPrefs()
		ss, ok := p.Prefs().Site(site)
		if !ok || ss.Popups != profile.ToggleAllow || ss.JavaScript != profile.ToggleBlock || ss.ContentBlocking != profile.ToggleBlock {
			t.Errorf("legacy choices lost: %+v", ss)
		}
		if engine.BlockLocalDevices(ps, site) != (i == 1) || b.clearOnLeave(x, site) != (i == 1) {
			t.Errorf("unexpected settings on open %d", i)
		}
		if i == 0 {
			if err := engine.SetBlockLocalDevices(ps, site, true); err != nil {
				t.Fatal(err)
			}
			b.setClearOnLeave(x, site, true)
			if err := engine.SetAutoplaySiteMode(p.Prefs(), site, engine.AutoplayAllow); err != nil {
				t.Fatal(err)
			}
			priv := profile.OpenPrivate(p.Prefs().Get(), nil)
			priv.LinkRegular(p)
			if engine.AutoplaySiteMode(priv.Prefs(), site) != engine.AutoplayAllow {
				t.Error("private session lost initial choice")
			}
			if err := engine.SetAutoplaySiteMode(priv.Prefs(), site, engine.AutoplayBlockAudio); err != nil {
				t.Fatal(err)
			}
			if err := engine.SetAutoplaySiteMode(p.Prefs(), "other.example", engine.AutoplayAllow); err != nil {
				t.Fatal(err)
			}
			if engine.AutoplaySiteMode(priv.Prefs(), site) != engine.AutoplayBlockAudio || engine.AutoplaySiteMode(p.Prefs(), site) != engine.AutoplayAllow {
				t.Error("autoplay choices crossed profiles")
			}
			priv.Close()
		}
		if err := p.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
