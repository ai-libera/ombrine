package ui

import (
	"image"
	"os"
	"runtime"
	"testing"
	"time"

	"browser/profile"
)

// TestLongTabsSoak runs hourly save and restart cycles with a large
// dormant session. Only the current window should survive a collection.
func TestLongTabsSoak(t *testing.T) {
	if os.Getenv("BROWSERGO_LONG_TABS") == "" {
		t.Skip("set BROWSERGO_LONG_TABS=1 for the two-week soak")
	}
	p, err := profile.Open(profile.Options{Dir: t.TempDir(), CacheBytes: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if err := p.SaveSession(largeSession(5000)); err != nil {
		t.Fatal(err)
	}
	var base uint64
	var g int
	for hour := 0; hour <= 14*24; hour++ {
		b := &Browser{prof: p, app: &app{prof: p}, cfg: Config{DPR: 1}}
		b.set.prefs = p.Prefs()
		b.restoreTabsInto(profile.SessionWindow{Session: p.LoadSession()})
		if len(b.tabs) != 5000 {
			t.Fatalf("hour %d: %d tabs", hour, len(b.tabs))
		}
		b.active = hour % len(b.tabs)
		b.finishRestore()
		b.saveSession(true)
		if hour%24 != 0 {
			continue
		}
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		t.Logf("day=%d heap=%d goroutines=%d", hour/24, m.HeapAlloc, runtime.NumGoroutine())
		if hour == 24 {
			base = m.HeapAlloc
			g = runtime.NumGoroutine()
		}
		if hour > 24 && (m.HeapAlloc > base+4<<20 || runtime.NumGoroutine() > g+8) {
			t.Fatal("session retained memory or event loops")
		}
		runtime.KeepAlive(b)
	}
}

func TestSessionIdleTick(t *testing.T) {
	p, err := profile.Open(profile.Options{Dir: t.TempDir(), CacheBytes: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	b := &Browser{prof: p}
	b.set.sessAt = time.Now()
	b.tabs = []*tab{{url: "https://example.test/"}}
	if n := testing.AllocsPerRun(10, b.tickSettings); n != 0 {
		t.Errorf("idle settings tick allocated %g times", n)
	}
}

func TestLargeWindowActivation(t *testing.T) {
	for _, n := range []int{1000, 5000} {
		srv, log := sessionServer(t)
		p := openSessionProfile(t, t.TempDir(), profile.StartupRestore)
		s := largeSession(n)
		// Use loopback for every URL, including tabs that should stay dormant.
		for i := range s.Tabs {
			s.Tabs[i].URL = srv.URL + "/idle"
		}
		s.Tabs[0].URL = srv.URL + "/first"
		s.Active = 0
		if err := p.SaveSession(s); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		h := startUIWith(t, Config{Profile: p})
		h.waitTitle("T/first")
		t.Logf("tabs=%d startup to active title=%v", n, time.Since(start))
		h.call(func() {
			if len(h.b.tabs) != n {
				t.Errorf("restored %d/%d", len(h.b.tabs), n)
				return
			}
			keep := h.b.tabs[n-1]
			h.b.closeTabsWhere(func(x *tab) bool { return x != keep })
			if len(h.b.tabs) != 1 || h.b.cur() != keep {
				t.Error("wrong survivor")
			}
		})
		h.waitTitle("T/idle")
		h.quit()
		p.Close()
		if count := log.count("GET /idle"); count != 1 {
			t.Fatalf("background requests on close: %d", count)
		}
	}
}

func TestLongTabPreviews(t *testing.T) {
	b := new(Browser)
	for i := 0; i < 100; i++ {
		x := new(tab)
		x.x.lastActive = time.Unix(int64(i), 0)
		b.tabs = append(b.tabs, x)
		b.limitTabSnapshots(x)
		x.snap = &image.RGBA{}
	}
	for i, x := range b.tabs {
		if (x.snap != nil) != (i >= 100-liveTabTarget) {
			t.Fatalf("wrong preview retention at %d", i)
		}
	}
}
