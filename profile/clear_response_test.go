package profile

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"browser/netload"
)

func TestClearResponseCredentials(t *testing.T) {
	dir := t.TempDir()
	p, err := Open(Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { p.Close() }()
	victim := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Clear-Site-Data", `"*"`)
	}))
	defer victim.Close()
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Clear-Site-Data", `"*"`)
		http.Redirect(w, r, victim.URL, http.StatusFound)
	}))
	defer other.Close()
	a, _ := netload.ParseURL(victim.URL)
	b, _ := netload.ParseURL(other.URL)
	o := netload.Origin(a)
	k := StorageKey{TopSite: SiteOf(o), Origin: o}
	p.LocalStorageFor(k).Set("secret", "retained")
	l := p.NewLoader()
	l.AllowPrivateNetwork = true
	for _, req := range []netload.Request{
		{URL: a, Credentials: netload.CredentialsOmit},
		{URL: a, Initiator: b, Credentials: netload.CredentialsSameOrigin},
		{URL: b, Initiator: a, Credentials: netload.CredentialsSameOrigin},
		{URL: b, Credentials: netload.CredentialsOmit},
	} {
		if _, err := l.Fetch(context.Background(), req); err != nil {
			t.Fatal(err)
		}
		if _, ok := p.LocalStorageFor(k).Get("secret"); !ok {
			t.Errorf("cleared storage for %v mode %v", req.URL, req.Credentials)
			p.LocalStorageFor(k).Set("secret", "retained")
		}
	}
	p.Close()
	reopened, err := Open(Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	p = reopened
	if v, _ := p.LocalStorageFor(k).Get("secret"); v != "retained" {
		t.Fatal("lost persistent data")
	}
}

type pausedCache struct {
	*DiskCache
	entered, release chan struct{}
	pause            bool
}

func (s *pausedCache) Save(r *netload.CachedResponse) {
	if s.pause {
		close(s.entered)
		<-s.release
	}
	s.DiskCache.Save(r)
}

func TestClearResponseSaveOrder(t *testing.T) {
	for _, mode := range []string{"200", "304"} {
		for _, scope := range []string{"all", "origin"} {
			t.Run(mode+"/"+scope, func(t *testing.T) {
				dir := t.TempDir()
				disk, err := OpenDiskCache(dir, 8<<20)
				if err != nil {
					t.Fatal(err)
				}
				defer disk.close()
				s := &pausedCache{disk, make(chan struct{}), make(chan struct{}), false}
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Cache-Control", "max-age=3600")
					w.Header().Set("ETag", `"v1"`)
					if r.Header.Get("If-None-Match") != "" {
						w.WriteHeader(304)
						return
					}
					w.Write([]byte("cached"))
				}))
				defer srv.Close()
				l := netload.NewLoader()
				l.AllowPrivateNetwork = true
				l.Cache.Store = s
				u, _ := netload.ParseURL(srv.URL)
				req := netload.Request{URL: u, Dest: netload.DestDocument}
				fetch := func() error { _, err := l.Fetch(context.Background(), req); return err }
				if mode == "304" {
					if err := fetch(); err != nil {
						t.Fatal(err)
					}
					req.Cache = netload.CacheNoCache
				}
				s.pause = true
				done := make(chan error, 1)
				go func() { done <- fetch() }()
				select {
				case <-s.entered:
				case <-time.After(5 * time.Second):
					close(s.release)
					t.Fatal("save never reached")
				}
				cleared := make(chan struct{})
				go func() {
					if scope == "origin" {
						l.Cache.ClearOrigin(u)
					} else {
						l.Cache.Clear()
					}
					close(cleared)
				}()
				// An ordered clear may wait for the pending save to finish.
				select {
				case <-cleared:
				case <-time.After(200 * time.Millisecond):
				}
				close(s.release)
				if err := <-done; err != nil {
					t.Fatal(err)
				}
				<-cleared
				disk.close()
				reopened, err := OpenDiskCache(dir, 8<<20)
				if err != nil {
					t.Fatal(err)
				}
				defer reopened.close()
				if reopened.Len() != 0 {
					t.Error("stale response on disk")
				}
				l.Cache.Store = reopened
				req.Cache = netload.CacheOnlyIfCached
				if err := fetch(); err == nil {
					t.Error("stale cache hit")
				}
			})
		}
	}
}
