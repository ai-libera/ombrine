package engine

import (
	"net/url"
	"testing"
	"time"

	"browser/platform/location"
	"browser/profile"
	"browser/webapi"
)

type locationStart struct {
	precise, high bool
	report        func(location.Fix, int)
	stopped       chan struct{}
}
type testLocation chan locationStart

func (f testLocation) StartLocation(precise, high bool, report func(location.Fix, int)) func() {
	s := locationStart{precise, high, report, make(chan struct{})}
	f <- s
	return func() { close(s.stopped) }
}

func geoWait[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(testTimeout):
		t.Fatal("location event missing")
	}
	var zero T
	return zero
}

func TestLocationLifecycle(t *testing.T) {
	provider := make(testLocation, 4)
	srv := newServer(t, map[string]string{"/": "<p>x"})
	cp := newCapPage(t, true, func(c *Config) { c.Location = provider })
	cp.load(srv.URL + "/")
	cp.SetVisible(false)
	got := make(chan location.Fix, 8)
	codes := make(chan int, 8)
	cp.do(func(d *Doc) {
		webHost{d.ds.h}.RequestLocation(webapi.PositionOptions{Watch: true, HighAccuracy: true, Timeout: 30000}, func(f location.Fix, code int) {
			if code == 0 {
				got <- f
			} else {
				codes <- code
			}
		})
	})
	cp.waitFor("hidden location", func(*Doc) bool { return cp.hidden && cp.capt.geoCount == 1 })
	if cp.pr.count() != 0 {
		t.Fatal("prompt in hidden tab")
	}
	cp.SetVisible(true)
	req, decide := cp.pr.next(t, 0)
	if !req.Location || req.TopOrigin != srv.URL {
		t.Fatal(req)
	}
	decide(PermissionDecision{Allow: true})
	first := geoWait(t, provider)
	if first.precise || first.high {
		t.Fatal("approximate started high accuracy")
	}
	speed := 5.0
	f := location.Fix{Latitude: 48.1234, Longitude: 2.1234, Accuracy: 1, Speed: &speed, Timestamp: time.Now().UnixMilli()}
	first.report(f, 0)
	coarse := geoWait(t, got)
	if coarse.Latitude == f.Latitude || coarse.Speed != nil || coarse.Accuracy < 3000 || !cp.CaptureState().Location {
		t.Fatal(coarse)
	}
	cp.StopMediaCapture()
	cp.SetVisible(false)
	geoWait(t, first.stopped)
	first.report(location.Fix{}, 1)
	cp.SetVisible(true)
	second := geoWait(t, provider)
	second.report(f, 0)
	if again := geoWait(t, got); coarse != again {
		t.Fatal("unstable grid", again)
	}
	if err := SetMediaPermission(cp.prefStore(), srv.URL, PermissionLocation, profile.ToggleBlock); err != nil {
		t.Fatal(err)
	}
	geoWait(t, second.stopped)
	if code := geoWait(t, codes); code != 1 {
		t.Fatal(code)
	}
	if cp.CaptureState().Location {
		t.Fatal("indicator after revoke")
	}
}

func TestLocationApproximation(t *testing.T) {
	t.Parallel()
	salt := []byte("profile salt")
	for _, lat := range []float64{-90, 0, 49, 89.999, 90} {
		f := location.Fix{Latitude: lat, Longitude: 180, Timestamp: 1}
		a := approximate(f, salt, "https://a.test")
		if !a.Valid() || a == approximate(f, salt, "https://b.test") {
			t.Fatal(a)
		}
		for range 100 {
			if a != approximate(f, salt, "https://a.test") {
				t.Fatal("averaging would reveal position")
			}
		}
	}
}

func TestLocationPolicy(t *testing.T) {
	t.Parallel()
	child := newServer(t, map[string]string{"/": "<p>child"})
	srv := newServer(t, map[string]string{"/": `<iframe id=a src="` + child.URL + `/"></iframe><iframe id=b allow=geolocation src="` + child.URL + `/"></iframe>`})
	cp := newCapPage(t, true)
	cp.load(srv.URL + "/")
	cp.waitFor("frames", func(d *Doc) bool { return docAt(d, "a") != nil && docAt(d, "b") != nil })
	cp.do(func(d *Doc) {
		if docAt(d, "a").permState(featLocation) != "denied" || docAt(d, "b").permState(featLocation) != "denied" {
			t.Error("delegation")
		}
		old := d.ds.org
		insecure := cp.newDoc(mustURL(t, "http://example.test/"))
		d.ds.org = insecure.org
		if d.ds.permState(featLocation) != "denied" {
			t.Error("insecure")
		}
		d.ds.org = old
		insecure.destroy()
	})
	if err := setLocationBlock(cp.cfg.Profile.Prefs(), true); err != nil {
		t.Fatal(err)
	}
	cp.do(func(d *Doc) {
		if d.ds.permState(featLocation) != "denied" {
			t.Error("global block")
		}
	})
}

func TestLocationPromptLimits(t *testing.T) {
	t.Parallel()
	srv := newServer(t, map[string]string{"/": "<p>x"})
	for _, dismiss := range []bool{false, true} {
		cp := newCapPage(t, true)
		cp.load(srv.URL + "/")
		limit := maxPromptsPerMinute
		if dismiss {
			limit = embargoDismissals
		}
		codes := make(chan int, 2)
		request := func(gesture bool) {
			cp.do(func(d *Doc) {
				if gesture {
					d.ds.notifyActivation()
				}
				webHost{d.ds.h}.RequestLocation(webapi.PositionOptions{}, func(_ location.Fix, code int) { codes <- code })
				d.ds.consumeActivation()
			})
		}
		for i := range limit {
			request(true)
			_, decide := cp.pr.next(t, i)
			decide(PermissionDecision{Dismissed: dismiss})
			if geoWait(t, codes) != 1 {
				t.Fatal("denial")
			}
			request(false)
			if geoWait(t, codes) != 1 {
				t.Fatal("gesture")
			}
		}
		request(true)
		if geoWait(t, codes) != 1 || cp.pr.count() != limit {
			t.Fatal("prompt limit")
		}
	}
}

func TestLocationPreciseAndCache(t *testing.T) {
	t.Parallel()
	provider := make(testLocation, 4)
	srv := newServer(t, map[string]string{"/": "<p>x"})
	cp := newCapPage(t, true, func(c *Config) { c.Location = provider })
	cp.load(srv.URL + "/")
	got := make(chan location.Fix, 4)
	request := func(maxAge uint32) {
		cp.do(func(d *Doc) {
			webHost{d.ds.h}.RequestLocation(webapi.PositionOptions{HighAccuracy: true, Timeout: 30000, MaximumAge: maxAge}, func(f location.Fix, code int) {
				if code != 0 {
					t.Errorf("position error %d", code)
				}
				got <- f
			})
		})
	}
	request(0)
	_, decide := cp.pr.next(t, 0)
	decide(PermissionDecision{Allow: true, Precise: true})
	start := geoWait(t, provider)
	if !start.precise || !start.high {
		t.Fatal("accuracy hint lost")
	}
	f := location.Fix{Latitude: 1, Longitude: 2, Accuracy: 3, Timestamp: time.Now().UnixMilli()}
	start.report(f, 0)
	if geoWait(t, got) != f {
		t.Fatal("precise fix changed")
	}
	geoWait(t, start.stopped)
	request(60000)
	if geoWait(t, got) != f || len(provider) != 0 {
		t.Fatal("missed cached fix")
	}
}

func TestLocationPrivate(t *testing.T) {
	t.Parallel()
	srv := newServer(t, map[string]string{"/": "<p>x"})
	cp := newCapPage(t, true, func(c *Config) { c.Profile = profile.OpenPrivate(profile.Prefs{}, nil) })
	cp.load(srv.URL + "/")
	codes := make(chan int, 1)
	cp.do(func(d *Doc) {
		webHost{d.ds.h}.RequestLocation(webapi.PositionOptions{}, func(_ location.Fix, code int) { codes <- code })
	})
	r, decide := cp.pr.next(t, 0)
	if r.CanRemember {
		t.Fatal("private remember")
	}
	decide(PermissionDecision{Allow: true, Remember: true})
	if geoWait(t, codes) != 3 || MediaPermission(cp.prefStore(), srv.URL, PermissionLocation) != "" {
		t.Fatal("private timeout or stored choice")
	}
}

func TestLocationLinkedPrivateBlock(t *testing.T) {
	t.Parallel()
	regular := profile.OpenInMemory()
	defer regular.Close()
	private := profile.OpenPrivate(profile.Prefs{}, nil)
	private.LinkRegular(regular)
	defer private.Close()
	provider := make(testLocation, 4)
	srv := newServer(t, map[string]string{"/": "<p>map"})
	cp := newCapPage(t, true, func(c *Config) { c.Profile = private; c.Location = provider })
	cp.load(srv.URL)
	codes := make(chan int, 4)
	cp.do(func(d *Doc) {
		webHost{d.ds.h}.RequestLocation(webapi.PositionOptions{Watch: true, Timeout: 30000}, func(_ location.Fix, code int) { codes <- code })
	})
	_, decide := cp.pr.next(t, 0)
	decide(PermissionDecision{Allow: true})
	stream := geoWait(t, provider)
	mediaSettingsAction(&SettingsContext{Prefs: regular.Prefs()}, url.Values{"op": {"location"}, "blocked": {"on"}})
	geoWait(t, stream.stopped)
	if code := geoWait(t, codes); code != 1 {
		t.Fatal(code)
	}
}
