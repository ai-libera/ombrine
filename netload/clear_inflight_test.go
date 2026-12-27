package netload

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

// TEST-01 / STATE-05: an in-flight HTTP response whose request started
// before CookieJar.Clear() must not resurrect cookies when it arrives
// after Clear(), while a new post-clear request stores cookies normally.
func TestClearCookiesDropsInFlightSetCookie(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			close(started)
			<-release
			http.SetCookie(w, &http.Cookie{Name: "resurrected", Value: "old", Path: "/"})
			w.Write([]byte("slow"))
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "fresh", Value: "new", Path: "/"})
		w.Write([]byte("fast"))
	}))
	defer srv.Close()

	jar := NewCookieJar()
	ld := &Loader{Jar: jar, AllowPrivateNetwork: true}
	slowURL, _ := url.Parse(srv.URL + "/slow")
	fastURL, _ := url.Parse(srv.URL + "/fast")

	// Pre-seed a cookie and start an in-flight request.
	jar.SetCookies(slowURL, []*http.Cookie{{Name: "before", Value: "1", Path: "/"}})
	done := make(chan error, 1)
	go func() {
		_, err := ld.Fetch(context.Background(), Request{URL: slowURL, Dest: DestDocument})
		done <- err
	}()
	<-started

	// Clear cookies while /slow is in flight, then let /slow complete.
	jar.Clear()
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("in-flight fetch failed: %v", err)
	}
	if got := jar.All(); len(got) != 0 {
		t.Fatalf("in-flight Set-Cookie resurrected cookies after Clear(): %+v", got)
	}

	// Post-clear request stores cookies normally (control line).
	if _, err := ld.Fetch(context.Background(), Request{URL: fastURL, Dest: DestDocument}); err != nil {
		t.Fatalf("post-clear fetch failed: %v", err)
	}
	got := jar.All()
	if len(got) != 1 || got[0].Name != "fresh" || got[0].Value != "new" {
		t.Fatalf("post-clear cookies = %+v, want [fresh=new]", got)
	}
}

// TEST-01 / STATE-05: an in-flight cacheable HTTP response (buffered or
// streamed) started before Cache.Clear() must not repopulate the cache
// when it finishes after Clear(), while a post-clear fetch caches normally.
func TestClearCacheDropsInFlightResponse(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=3600")
		if r.URL.Path == "/slow" {
			close(started)
			<-release
			w.Write([]byte("stale-body"))
			return
		}
		w.Write([]byte("fresh-body"))
	}))
	defer srv.Close()

	cache := NewCache(1 << 20)
	ld := &Loader{Cache: cache, AllowPrivateNetwork: true}
	slowURL, _ := url.Parse(srv.URL + "/slow")
	fastURL, _ := url.Parse(srv.URL + "/fast")

	done := make(chan error, 1)
	go func() {
		_, err := ld.Fetch(context.Background(), Request{URL: slowURL, Dest: DestDocument})
		done <- err
	}()
	<-started

	cache.Clear()
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("in-flight fetch failed: %v", err)
	}
	if cache.Len() != 0 {
		t.Fatalf("in-flight response repopulated cleared cache: len=%d", cache.Len())
	}

	// Post-clear request populates cache normally (control line).
	if _, err := ld.Fetch(context.Background(), Request{URL: fastURL, Dest: DestDocument}); err != nil {
		t.Fatalf("post-clear fetch failed: %v", err)
	}
	if cache.Len() != 1 {
		t.Fatalf("post-clear cache len = %d, want 1", cache.Len())
	}
}

// TEST-01 / STATE-05: an in-flight 304 revalidation response started before
// Cache.Clear() must not restore or freshen the cleared cache entry.
func TestClearCacheDropsInFlight304(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if hits == 1 {
			w.Header().Set("ETag", `"v1"`)
			w.Header().Set("Cache-Control", "no-cache")
			w.Write([]byte("initial"))
			return
		}
		close(started)
		<-release
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.WriteHeader(http.StatusNotModified)
	}))
	defer srv.Close()

	cache := NewCache(1 << 20)
	ld := &Loader{Cache: cache, AllowPrivateNetwork: true}
	u, _ := url.Parse(srv.URL + "/reval")

	if _, err := ld.Fetch(context.Background(), Request{URL: u, Dest: DestDocument}); err != nil {
		t.Fatal(err)
	}
	if cache.Len() != 1 {
		t.Fatalf("expected cached entry before revalidation, len=%d", cache.Len())
	}

	done := make(chan error, 1)
	go func() {
		_, err := ld.Fetch(context.Background(), Request{URL: u, Dest: DestDocument})
		done <- err
	}()
	<-started

	cache.Clear()
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("revalidation fetch failed: %v", err)
	}
	if cache.Len() != 0 {
		t.Fatalf("in-flight 304 repopulated cleared cache: len=%d", cache.Len())
	}
}

// TEST-01 / STATE-05: an in-flight HTTPS response with Strict-Transport-Security
// arriving after HSTS.Clear() must not resurrect dynamic HSTS state.
func TestClearHSTSDropsInFlightHeader(t *testing.T) {
	hsts := NewHSTS()
	hsts.DisablePreload = true
	u, _ := url.Parse("https://hsts-inflight.example/")

	genBefore := hsts.ClearGen()
	hsts.Clear()

	// Pre-clear generation must be rejected.
	if changed := hsts.processHeaderGen(u, []string{"max-age=86400"}, genBefore, true); changed {
		t.Fatal("pre-clear HSTS header should not have been stored")
	}
	if hsts.ShouldUpgrade("hsts-inflight.example") {
		t.Fatal("pre-clear HSTS header resurrected dynamic entry after Clear()")
	}

	// Post-clear generation succeeds (control line).
	genAfter := hsts.ClearGen()
	if changed := hsts.processHeaderGen(u, []string{"max-age=86400"}, genAfter, true); !changed {
		t.Fatal("post-clear HSTS header was not stored")
	}
	if !hsts.ShouldUpgrade("hsts-inflight.example") {
		t.Fatal("expected post-clear HSTS entry to be present")
	}
}

func TestClearCacheDropsPendingStream(t *testing.T) {
	srv, _ := streamServer(t, 50*time.Millisecond)
	l := NewLoader()
	_, st, err := l.FetchStream(t.Context(), Request{URL: mustURL(t, srv.URL+"/doc?cache"), Dest: DestDocument})
	if err != nil || st == nil {
		t.Fatalf("expected stream, got %v, %v", st, err)
	}
	l.Cache.Clear()
	if _, err := st.ReadAll(); err != nil {
		t.Fatal(err)
	}
	if l.Cache.Len() != 0 {
		t.Fatal("pending stream repopulated cleared cache")
	}
}

func TestClearCookiesDuringWebSocketHandshake(t *testing.T) {
	jar := NewCookieJar()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		jar.Clear()
		w.Header().Set("Connection", "Upgrade")
		w.Header().Set("Upgrade", "websocket")
		w.Header().Set("Sec-WebSocket-Accept", WebSocketAccept(r.Header.Get("Sec-WebSocket-Key")))
		http.SetCookie(w, &http.Cookie{Name: "ws", Value: "stale", Path: "/"})
		w.WriteHeader(http.StatusSwitchingProtocols)
	}))
	defer srv.Close()
	l := &Loader{Jar: jar, AllowPrivateNetwork: true}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	wc, err := l.DialWebSocket(ctx, WebSocketRequest{URL: wsURL(srv, "/"), Initiator: mustURL(t, srv.URL), Origin: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	wc.Conn.Close()
	if len(jar.All()) != 0 {
		t.Error("handshake restored cookies after clear")
	}
}
