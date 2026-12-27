package netload

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSecGap1ClearSiteDataParser(t *testing.T) {
	cases := []struct {
		in   []string
		want ClearSiteData
	}{
		{nil, ClearSiteData{}},
		{[]string{`"cache"`}, ClearSiteData{Cache: true}},
		{[]string{`"cookies", "storage"`}, ClearSiteData{Cookies: true, Storage: true}},
		{[]string{`"executionContexts"`}, ClearSiteData{ExecutionContexts: true}},
		{[]string{`"*"`}, ClearSiteData{Cache: true, Cookies: true, Storage: true, ExecutionContexts: true}},
		{[]string{`"cache"`, `"cookies"`}, ClearSiteData{Cache: true, Cookies: true}},
		// Case-sensitive, must be quoted, parameters/unknown ignored.
		{[]string{`cache, "Cache", "COOKIES", "unknown", "storage";foo=1`}, ClearSiteData{}},
		{[]string{`"unclosed`}, ClearSiteData{}},
		{[]string{`  , "cache" , "bad" , "cookies"  `}, ClearSiteData{Cache: true, Cookies: true}},
		// Oversized input must be bounded and not panic.
		{[]string{strings.Repeat(`"x",`, 4000) + `"cookies"`}, ClearSiteData{}},
	}
	for _, tc := range cases {
		if got := ParseClearSiteData(tc.in); got != tc.want {
			t.Errorf("ParseClearSiteData(%q) = %+v, want %+v", tc.in, got, tc.want)
		}
	}
}

func FuzzParseClearSiteData(f *testing.F) {
	f.Add(`"cache", "cookies", "storage", "executionContexts"`)
	f.Add(`"*"`)
	f.Add(`"cache";p=1, unquoted, "\x"`)
	f.Fuzz(func(t *testing.T, s string) {
		_ = ParseClearSiteData([]string{s})
	})
}

func TestSecGap1ClearSiteDataHTTP(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/seed":
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: "secret", Path: "/"})
			w.Header().Set("Cache-Control", "max-age=3600")
			w.Write([]byte("seeded"))
		case "/cached":
			n := hits.Add(1)
			w.Header().Set("Cache-Control", "max-age=3600")
			if n == 1 {
				w.Write([]byte("first"))
			} else {
				w.Write([]byte("second"))
			}
		case "/clear-cookies":
			// Even if Set-Cookie is on the same response, Clear-Site-Data wipes it.
			http.SetCookie(w, &http.Cookie{Name: "same", Value: "nope", Path: "/"})
			w.Header().Set("Clear-Site-Data", `"cookies"`)
			w.Write([]byte("cleared"))
		case "/clear-cache":
			w.Header().Set("Clear-Site-Data", `"cache"`)
			w.Header().Set("Cache-Control", "max-age=3600")
			w.Write([]byte("nocache"))
		case "/clear-all":
			w.Header().Set("Clear-Site-Data", `"*"`)
			w.Write([]byte("all"))
		}
	}))
	defer srv.Close()

	// Also seed a second origin on a different port to verify ClearOrigin scoping.
	otherSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "max-age=3600")
		w.Write([]byte("other"))
	}))
	defer otherSrv.Close()

	ld := NewLoader()
	ld.AllowPrivateNetwork = true
	var gotCSD ClearSiteData
	var csdCalls atomic.Int32
	ld.OnClearSiteData = func(_ *url.URL, d ClearSiteData) {
		gotCSD = d
		csdCalls.Add(1)
	}

	mustFetch := func(raw string) *Response {
		t.Helper()
		u, err := ParseURL(raw)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := ld.Fetch(context.Background(), Request{URL: u, Dest: DestDocument})
		if err != nil {
			t.Fatalf("Fetch %s: %v", raw, err)
		}
		return resp
	}

	// Seed cookie + cache on primary origin and cache on other origin.
	mustFetch(srv.URL + "/seed")
	mustFetch(srv.URL + "/cached")
	mustFetch(otherSrv.URL + "/keep")
	if r := mustFetch(srv.URL + "/cached"); !r.FromCache {
		t.Fatal("expected cache hit before Clear-Site-Data")
	}

	// 1. Clear-Site-Data: "cookies" clears existing & same-response cookies.
	mustFetch(srv.URL + "/clear-cookies")
	su, _ := ParseURL(srv.URL + "/")
	if cs := ld.Jar.Cookies(su); len(cs) != 0 {
		t.Errorf("cookies survived Clear-Site-Data: %+v", cs)
	}
	if !gotCSD.Cookies || gotCSD.Cache {
		t.Errorf("OnClearSiteData got %+v, want Cookies only", gotCSD)
	}

	// 2. Clear-Site-Data: "cache" clears only this origin's cache, not otherSrv.
	mustFetch(srv.URL + "/clear-cache")
	if r := mustFetch(srv.URL + "/cached"); r.FromCache || string(r.Body) != "second" {
		t.Errorf("cache survived Clear-Site-Data: fromCache=%v body=%q", r.FromCache, r.Body)
	}
	if r := mustFetch(otherSrv.URL + "/keep"); !r.FromCache {
		t.Errorf("other origin cache was wrongly evicted by Clear-Site-Data")
	}

	// 3. Clear-Site-Data: "*" sets all flags.
	mustFetch(srv.URL + "/clear-all")
	if !gotCSD.Cache || !gotCSD.Cookies || !gotCSD.Storage || !gotCSD.ExecutionContexts {
		t.Errorf("Clear-Site-Data \"*\" callback = %+v", gotCSD)
	}

	// 4. Non-trustworthy plain http:// host must ignore Clear-Site-Data.
	insecureSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/seed":
			http.SetCookie(w, &http.Cookie{Name: "k", Value: "v", Path: "/"})
		case "/clear":
			w.Header().Set("Clear-Site-Data", `"*"`)
		}
		w.Write([]byte("ok"))
	}))
	defer insecureSrv.Close()
	iu, _ := ParseURL(insecureSrv.URL)
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, iu.Host)
		},
	}
	defer tr.CloseIdleConnections()
	ld2 := NewLoader()
	ld2.Client = &http.Client{Transport: tr}
	var insecureCalls atomic.Int32
	ld2.OnClearSiteData = func(*url.URL, ClearSiteData) { insecureCalls.Add(1) }
	uSeed, _ := ParseURL("http://insecure.example/seed")
	uClear, _ := ParseURL("http://insecure.example/clear")
	if _, err := ld2.Fetch(context.Background(), Request{URL: uSeed, Dest: DestDocument}); err != nil {
		t.Fatal(err)
	}
	if _, err := ld2.Fetch(context.Background(), Request{URL: uClear, Dest: DestDocument}); err != nil {
		t.Fatal(err)
	}
	if cs := ld2.Jar.Cookies(uSeed); len(cs) != 1 || cs[0].Value != "v" {
		t.Errorf("insecure http:// Clear-Site-Data cleared cookies: %+v", cs)
	}
	if insecureCalls.Load() != 0 {
		t.Errorf("insecure http:// invoked OnClearSiteData %d times", insecureCalls.Load())
	}
}

// TestSecGap1InFlightVsClear verifies STATE-05: an HTTP response that was
// already in flight when Clear() / RemoveSite() / ClearOrigin() ran must
// not restore cookies, HTTP cache entries (whole or streamed), or HSTS.
func TestSecGap1InFlightVsClear(t *testing.T) {
	started := make(chan struct{}, 4)
	release := make(chan struct{})
	var reqNum atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := reqNum.Add(1)
		if r.URL.Query().Get("slow") == "1" {
			started <- struct{}{}
			<-release
		}
		http.SetCookie(w, &http.Cookie{Name: "tok", Value: r.URL.Query().Get("v"), Path: "/"})
		w.Header().Set("Cache-Control", "max-age=3600")
		w.Write([]byte("body-" + r.URL.Query().Get("v") + "-" + string(rune('0'+n))))
	}))
	defer srv.Close()

	ld := NewLoader()
	ld.AllowPrivateNetwork = true
	jar := ld.Jar.(*CookieJar)

	// 1. Whole-body in-flight request vs Jar.Clear() and Cache.Clear().
	uSlow, _ := ParseURL(srv.URL + "/res?slow=1&v=stale")
	done := make(chan error, 1)
	go func() {
		_, err := ld.Fetch(context.Background(), Request{URL: uSlow, Dest: DestDocument})
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for slow request to start")
	}
	jar.Clear()
	ld.Cache.Clear()
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("slow fetch: %v", err)
	}
	if cs := jar.Cookies(uSlow); len(cs) != 0 {
		t.Errorf("pre-clear in-flight response restored cookie: %+v", cs)
	}
	if ld.Cache.Len() != 0 {
		t.Errorf("pre-clear in-flight response restored HTTP cache: len=%d", ld.Cache.Len())
	}

	// Control: a fresh post-clear request DOES store its cookie and cache entry.
	uFresh, _ := ParseURL(srv.URL + "/res?v=fresh")
	if _, err := ld.Fetch(context.Background(), Request{URL: uFresh, Dest: DestDocument}); err != nil {
		t.Fatal(err)
	}
	if cs := jar.Cookies(uFresh); len(cs) != 1 || cs[0].Value != "fresh" {
		t.Errorf("post-clear fresh request did not store cookie: %+v", cs)
	}
	if r, err := ld.Fetch(context.Background(), Request{URL: uFresh, Dest: DestDocument}); err != nil || !r.FromCache {
		t.Errorf("post-clear fresh request was not cached: fromCache=%v err=%v", r != nil && r.FromCache, err)
	}

	// 2. Streamed response whose body finishes AFTER Cache.ClearOrigin().
	streamStarted := make(chan struct{}, 1)
	streamRelease := make(chan struct{})
	ssrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("Cache-Control", "max-age=3600")
		w.Write([]byte(strings.Repeat("a", 2048)))
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
		streamStarted <- struct{}{}
		<-streamRelease
		w.Write([]byte("tail"))
	}))
	defer ssrv.Close()
	uStream, _ := ParseURL(ssrv.URL + "/page")
	resp, st, err := ld.FetchStream(context.Background(), Request{URL: uStream, Dest: DestDocument})
	if err != nil {
		t.Fatalf("FetchStream: %v", err)
	}
	_ = resp
	select {
	case <-streamStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("stream did not start")
	}
	ld.Cache.ClearOrigin(uStream)
	close(streamRelease)
	if st != nil {
		if _, err := st.ReadAll(); err != nil {
			t.Fatalf("ReadAll: %v", err)
		}
	}
	if r, err := ld.Fetch(context.Background(), Request{URL: uStream, Dest: DestDocument, Cache: CacheOnlyIfCached}); err == nil {
		t.Errorf("pre-clear streamed response populated cache after ClearOrigin: %q", r.Body)
	}

	// 3. HSTS clear generation rejects stale pre-clear ProcessHeader.
	h := NewHSTS()
	hu, _ := ParseURL("https://hsts-race.example/")
	gen := h.ClearGen()
	h.Clear()
	if h.processHeaderGen(hu, []string{"max-age=3600"}, gen, true) {
		t.Errorf("pre-clear HSTS header stored after Clear")
	}
	if h.ShouldUpgrade("hsts-race.example") {
		t.Errorf("hsts-race.example unexpectedly in HSTS after Clear")
	}
	// Control: post-clear generation succeeds.
	if !h.processHeaderGen(hu, []string{"max-age=3600"}, h.ClearGen(), true) || !h.ShouldUpgrade("hsts-race.example") {
		t.Errorf("post-clear HSTS header failed to store")
	}
}

func TestSecGap1MuxHostsPartitionedAndCleared(t *testing.T) {
	ld := NewLoader()
	u, _ := ParseURL("https://cdn.example/app.js")
	partA := "https://a.example cross-site"
	partB := "https://b.example cross-site"
	ld.mux.add(partA, u.Scheme, u.Host)
	if !ld.MultiplexedIn(partA, u) {
		t.Fatal("expected mux hit in partition A")
	}
	if ld.MultiplexedIn(partB, u) {
		t.Errorf("mux hint leaked from partition A to partition B")
	}
	if ld.Multiplexed(u) {
		t.Errorf("cross-site mux hint leaked to first-party partition")
	}
	// Opaque partition records nothing.
	ld.mux.add("", u.Scheme, u.Host)
	if ld.MultiplexedIn("", u) {
		t.Errorf("opaque partition recorded mux hint")
	}
	// CloseIdleConnections clears both muxHosts and hostSpaces.
	ld.spaces.record("foo.example", AddressPrivate)
	ld.CloseIdleConnections()
	if ld.MultiplexedIn(partA, u) {
		t.Errorf("muxHosts survived CloseIdleConnections")
	}
	if _, ok := ld.spaces.get("foo.example"); ok {
		t.Errorf("hostSpaces survived CloseIdleConnections")
	}
}

func TestClearResponseWithoutJar(t *testing.T) {
	var calls int
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Clear-Site-Data", `"*"`)
	}))
	defer s.Close()
	l := NewLoader()
	l.Jar = nil
	l.AllowPrivateNetwork = true
	defer l.CloseIdleConnections()
	l.OnClearSiteData = func(*url.URL, ClearSiteData) { calls++ }
	u, _ := ParseURL(s.URL)
	for _, mode := range []CredentialsMode{CredentialsOmit, CredentialsInclude} {
		if _, err := l.Fetch(context.Background(), Request{URL: u, Credentials: mode}); err != nil {
			t.Fatal(err)
		}
		if mode == CredentialsOmit && calls != 0 {
			t.Error("omit triggered clearing")
		}
	}
	if calls != 1 {
		t.Errorf("got %d clears, want one", calls)
	}
}
