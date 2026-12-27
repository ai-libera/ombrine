package profile

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"browser/netload"
)

func TestSecGap1ClearSiteDataEndToEnd(t *testing.T) {
	dir := t.TempDir()
	p, err := Open(Options{Dir: dir})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer p.Close()

	var hookCalls atomic.Int32
	defer p.WatchClearContext(func(origin string, execution bool) ([]<-chan struct{}, func()) {
		hookCalls.Add(1)
		return nil, nil
	})()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/seed":
			http.SetCookie(w, &http.Cookie{Name: "s", Value: "1", Path: "/"})
			w.Header().Set("Cache-Control", "max-age=3600")
			w.Write([]byte("seeded"))
		case "/logout":
			w.Header().Set("Clear-Site-Data", `"cache", "cookies", "storage"`)
			w.Write([]byte("bye"))
		}
	}))
	defer srv.Close()

	otherSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "max-age=3600")
		w.Write([]byte("other-keep"))
	}))
	defer otherSrv.Close()

	ld := p.NewLoader()
	ld.AllowPrivateNetwork = true

	uSeed, _ := netload.ParseURL(srv.URL + "/seed")
	uLogout, _ := netload.ParseURL(srv.URL + "/logout")
	uOther, _ := netload.ParseURL(otherSrv.URL + "/keep")
	origA := netload.Origin(uSeed)
	origB := netload.Origin(uOther)

	// Seed cookies, HTTP cache (memory + disk), localStorage, and bucket storage.
	if _, err := ld.Fetch(context.Background(), netload.Request{URL: uSeed, Dest: netload.DestDocument}); err != nil {
		t.Fatal(err)
	}
	if _, err := ld.Fetch(context.Background(), netload.Request{URL: uOther, Dest: netload.DestDocument}); err != nil {
		t.Fatal(err)
	}
	kA := StorageKey{TopSite: SiteOf(origA), Origin: origA}
	kB := StorageKey{TopSite: SiteOf(origB), Origin: origB}
	stA := p.LocalStorageFor(kA)
	if err := stA.Set("k", "vA"); err != nil {
		t.Fatal(err)
	}
	stB := p.LocalStorageFor(kB)
	if err := stB.Set("k", "vB"); err != nil {
		t.Fatal(err)
	}
	if err := cachePut(t, p.StorageBucket(kA), "c1", "https://x/1", 64); err != nil {
		t.Fatal(err)
	}
	if err := cachePut(t, p.StorageBucket(kB), "c2", "https://x/2", 64); err != nil {
		t.Fatal(err)
	}
	// Ensure disk cache has flushed pending saves before Clear-Site-Data.
	if err := p.Flush(); err != nil {
		t.Fatal(err)
	}

	// Trigger Clear-Site-Data on origA.
	if _, err := ld.Fetch(context.Background(), netload.Request{URL: uLogout, Dest: netload.DestDocument}); err != nil {
		t.Fatal(err)
	}

	if cs := p.Cookies().Cookies(uSeed); len(cs) != 0 {
		t.Errorf("cookies not cleared: %+v", cs)
	}
	if _, ok := p.LocalStorageFor(kA).Get("k"); ok {
		t.Errorf("localStorage for %s not cleared", origA)
	}
	if v, ok := p.LocalStorageFor(kB).Get("k"); !ok || v != "vB" {
		t.Errorf("other origin localStorage wrongly cleared: %q %v", v, ok)
	}
	if cacheHas(t, p.StorageBucket(kA), "c1", "https://x/1") {
		t.Errorf("Cache API for %s not cleared", origA)
	}
	if !cacheHas(t, p.StorageBucket(kB), "c2", "https://x/2") {
		t.Errorf("other origin Cache API wrongly cleared")
	}
	// Both memory cache and DiskCache for origA must be gone, while origB remains.
	if _, err := ld.Fetch(context.Background(), netload.Request{URL: uSeed, Dest: netload.DestDocument, Cache: netload.CacheOnlyIfCached}); err == nil {
		t.Errorf("HTTP cache for %s survived Clear-Site-Data", origA)
	}
	if r, err := ld.Fetch(context.Background(), netload.Request{URL: uOther, Dest: netload.DestDocument, Cache: netload.CacheOnlyIfCached}); err != nil || !r.FromCache {
		t.Errorf("other origin HTTP cache wrongly evicted: err=%v", err)
	}
	if hookCalls.Load() == 0 {
		t.Errorf("profile observer was not notified")
	}
}
