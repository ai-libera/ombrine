package netload

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// TestSecGap1InFlightClearBehavior uses only pre-existing netload APIs so
// it can also be run directly against the pristine tree to prove that
// pre-clear in-flight HTTP responses previously restored cookies and
// HTTP cache entries after Clear() (STATE-05).
func TestSecGap1InFlightClearBehavior(t *testing.T) {
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("slow") == "1" {
			started <- struct{}{}
			<-release
		}
		http.SetCookie(w, &http.Cookie{Name: "tok", Value: r.URL.Query().Get("v"), Path: "/"})
		w.Header().Set("Cache-Control", "max-age=3600")
		w.Write([]byte("val-" + r.URL.Query().Get("v")))
	}))
	defer srv.Close()

	ld := NewLoader()
	ld.AllowPrivateNetwork = true
	jar := ld.Jar.(*CookieJar)

	uSlow, _ := ParseURL(srv.URL + "/item?slow=1&v=stale")
	done := make(chan error, 1)
	go func() {
		_, err := ld.Fetch(context.Background(), Request{URL: uSlow, Dest: DestDocument})
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for slow request")
	}
	jar.Clear()
	ld.Cache.Clear()
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("slow fetch: %v", err)
	}
	if cs := jar.Cookies(uSlow); len(cs) != 0 {
		t.Errorf("pre-clear in-flight response restored cookies after Clear(): %+v", cs)
	}
	if ld.Cache.Len() != 0 {
		t.Errorf("pre-clear in-flight response restored HTTP cache after Clear(): len=%d", ld.Cache.Len())
	}
}

// TestSecGap1ClearSiteDataBehavior uses only pre-existing netload APIs so
// it also proves failure on pristine before Clear-Site-Data was added (STATE-03).
func TestSecGap1ClearSiteDataBehavior(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/seed":
			http.SetCookie(w, &http.Cookie{Name: "s", Value: "1", Path: "/"})
			w.Header().Set("Cache-Control", "max-age=3600")
			w.Write([]byte("hit-" + string(rune('0'+hits.Add(1)))))
		case "/logout":
			w.Header().Set("Clear-Site-Data", `"cookies", "cache"`)
			w.Write([]byte("bye"))
		}
	}))
	defer srv.Close()

	ld := NewLoader()
	ld.AllowPrivateNetwork = true
	uSeed, _ := ParseURL(srv.URL + "/seed")
	uLogout, _ := ParseURL(srv.URL + "/logout")

	if _, err := ld.Fetch(context.Background(), Request{URL: uSeed, Dest: DestDocument}); err != nil {
		t.Fatal(err)
	}
	if _, err := ld.Fetch(context.Background(), Request{URL: uLogout, Dest: DestDocument}); err != nil {
		t.Fatal(err)
	}
	if cs := ld.Jar.Cookies(uSeed); len(cs) != 0 {
		t.Errorf("Clear-Site-Data \"cookies\" did not clear cookies: %+v", cs)
	}
	if r, err := ld.Fetch(context.Background(), Request{URL: uSeed, Dest: DestDocument}); err != nil || r.FromCache {
		t.Errorf("Clear-Site-Data \"cache\" did not clear cache: fromCache=%v err=%v", r != nil && r.FromCache, err)
	}
}
