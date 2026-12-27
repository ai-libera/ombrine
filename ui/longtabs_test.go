package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"browser/profile"
)

func largeSession(n int) profile.Session {
	s := profile.Session{Active: n - 1}
	for i := 0; i < n; i++ {
		s.Tabs = append(s.Tabs, profile.SessionTab{URL: fmt.Sprintf("https://example.test/article/%d", i), Title: fmt.Sprintf("Article number %d", i)})
	}
	return s
}

func TestLongTabsRestore(t *testing.T) {
	p, err := profile.Open(profile.Options{Dir: t.TempDir(), CacheBytes: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for _, n := range []int{1000, 5000} {
		s := largeSession(n)
		start := time.Now()
		if err := p.SaveSession(s); err != nil {
			t.Fatal(err)
		}
		save := time.Since(start)
		info, err := os.Stat(filepath.Join(p.Dir(), "session.json"))
		if err != nil {
			t.Fatal(err)
		}
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		g := runtime.NumGoroutine()
		start = time.Now()
		b := &Browser{prof: p, app: &app{prof: p}, cfg: Config{DPR: 1}}
		b.set.prefs = p.Prefs()
		sw := profile.SessionWindow{Session: p.LoadSession()}
		active := b.restoreTabsInto(sw)
		b.finishRestore()
		elapsed := time.Since(start)
		runtime.GC()
		runtime.ReadMemStats(&after)
		start = time.Now()
		snap := b.sessionSnapshot()
		snapshot := time.Since(start)
		t.Logf("requested=%d disk=%d restored=%d bytes=%d save=%v startup=%v heap/tab=%d goroutines=%d snapshot=%v", n, len(sw.Tabs), len(b.tabs), info.Size(), save, elapsed, (int64(after.HeapAlloc)-int64(before.HeapAlloc))/int64(max(1, len(b.tabs))), runtime.NumGoroutine()-g, snapshot)
		if len(snap.Tabs) != n || active == nil || active.url != s.Tabs[n-1].URL {
			t.Errorf("incomplete restore of %d tabs", n)
		}
		for _, x := range b.tabs {
			if x.x.disc == nil || x.loading {
				t.Fatal("eager load")
			}
			b.closePage(x.page, x)
		}
		if !b.waitPagesClosed(5 * time.Second) {
			t.Fatal("close timeout")
		}
	}
}
