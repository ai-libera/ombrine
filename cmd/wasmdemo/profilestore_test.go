package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"browser/netload"
	"browser/profile"
	"browser/profile/vault"
	"browser/profile/webstore"
)

const testProfileToken = "profile-secret-canary-distinct-from-relay"

func testProfileServer(t *testing.T, quota int64, ttl time.Duration, hosts ...string) (*server, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "webprofile")
	ps, err := newProfileStore(dir, quota, ttl)
	if err != nil {
		t.Fatalf("newProfileStore: %v", err)
	}
	s := testServer(t, hosts...)
	s.profileToken = testProfileToken
	s.profile = ps
	s.config, _ = json.Marshal(map[string]string{
		"proxy":        "ws://127.0.0.1:8090/dial",
		"token":        testToken,
		"home":         "",
		"profile":      "/profile/v1",
		"profileToken": testProfileToken,
	})
	return s, dir
}

func TestProfileEndpointsOriginAndTokenAuth(t *testing.T) {
	s, _ := testProfileServer(t, defaultProfileQuota, defaultLeaseTTL, "demo.example")
	h := s.handler()

	// Missing, wrong, or relay-only token -> 401.
	for _, hdr := range []map[string]string{
		{"Sec-Fetch-Site": "same-origin"},
		{"Sec-Fetch-Site": "same-origin", "X-Profile-Token": "wrong"},
		{"Sec-Fetch-Site": "same-origin", "X-Profile-Token": testToken}, // relay token must not auth profile
	} {
		w := get(t, h, "GET", "/profile/v1/status", "127.0.0.1:8080", hdr)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%v: status %d, want 401", hdr, w.Code)
		}
		if got := w.Header().Get("Cross-Origin-Resource-Policy"); got != "same-origin" {
			t.Errorf("CORP = %q, want same-origin", got)
		}
		if got := w.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("Cache-Control = %q, want no-store", got)
		}
		if got := w.Header().Get("Access-Control-Allow-Origin"); got != "" {
			t.Errorf("ACAO = %q, want empty", got)
		}
	}

	// Cross-origin, cross-site, same-site, Sec-Fetch-Site: none, navigate mode, and DNS rebinding -> 403.
	for _, tc := range []struct {
		host string
		hdr  map[string]string
	}{
		{"127.0.0.1:8080", map[string]string{"X-Profile-Token": testProfileToken, "Sec-Fetch-Site": "cross-site"}},
		{"127.0.0.1:8080", map[string]string{"X-Profile-Token": testProfileToken, "Sec-Fetch-Site": "same-site"}},
		{"127.0.0.1:8080", map[string]string{"X-Profile-Token": testProfileToken, "Sec-Fetch-Site": "none"}},
		{"127.0.0.1:8080", map[string]string{"X-Profile-Token": testProfileToken, "Sec-Fetch-Site": "same-origin", "Sec-Fetch-Mode": "navigate"}},
		{"127.0.0.1:8080", map[string]string{"X-Profile-Token": testProfileToken, "Origin": "http://evil.example"}},
		{"rebind.attacker.example:8080", map[string]string{"X-Profile-Token": testProfileToken, "Sec-Fetch-Site": "same-origin"}},
	} {
		w := get(t, h, "GET", "/profile/v1/status", tc.host, tc.hdr)
		if w.Code != http.StatusForbidden {
			t.Errorf("host=%q hdr=%v: status %d, want 403", tc.host, tc.hdr, w.Code)
		}
	}

	// Valid same-origin + token -> 200.
	w := get(t, h, "GET", "/profile/v1/status", "127.0.0.1:8080", map[string]string{
		"X-Profile-Token": testProfileToken,
		"Sec-Fetch-Site":  "same-origin",
		"Sec-Fetch-Mode":  "same-origin",
		"Origin":          "http://127.0.0.1:8080",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("valid status = %d body=%s", w.Code, w.Body.String())
	}

	// Disabled profile server (default) returns 404 on /profile/v1/status.
	defaultSrv := testServer(t).handler()
	wOff := get(t, defaultSrv, "GET", "/profile/v1/status", "127.0.0.1:8080", map[string]string{
		"X-Profile-Token": testProfileToken,
		"Sec-Fetch-Site":  "same-origin",
	})
	if wOff.Code != http.StatusNotFound {
		t.Fatalf("disabled profile status = %d, want 404", wOff.Code)
	}
}

func TestProfileRateLimit(t *testing.T) {
	s, _ := testProfileServer(t, defaultProfileQuota, defaultLeaseTTL)
	s.profile.rateBurst = 3
	s.profile.rateTokens = 3
	s.profile.ratePerSec = 0.001
	h := s.handler()

	hdr := map[string]string{"X-Profile-Token": testProfileToken, "Sec-Fetch-Site": "same-origin"}
	for i := 0; i < 3; i++ {
		if w := get(t, h, "GET", "/profile/v1/status", "127.0.0.1:8080", hdr); w.Code != http.StatusOK {
			t.Fatalf("req %d: status %d, want 200", i, w.Code)
		}
	}
	w := get(t, h, "GET", "/profile/v1/status", "127.0.0.1:8080", hdr)
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
		t.Fatalf("4th req: status %d Retry-After=%q, want 429", w.Code, w.Header().Get("Retry-After"))
	}
}

func TestProfilePathTraversalRejected(t *testing.T) {
	s, _ := testProfileServer(t, defaultProfileQuota, defaultLeaseTTL)
	h := s.handler()
	hdr := map[string]string{"X-Profile-Token": testProfileToken, "Sec-Fetch-Site": "same-origin"}

	for _, bad := range []string{"../meta.json", "prefs.json", "ABCDEF0123456789abcdef0123456789", "short", "..%2fmeta.json"} {
		w := get(t, h, "GET", "/profile/v1/objects/"+bad, "127.0.0.1:8080", hdr)
		if w.Code == http.StatusOK {
			t.Errorf("mux bad object %q: status 200, want refusal", bad)
		}
		w2 := get(t, http.HandlerFunc(s.profileHandler), "GET", "/profile/v1/objects/"+bad, "127.0.0.1:8080", hdr)
		if w2.Code != http.StatusBadRequest {
			t.Errorf("direct bad object %q: status %d, want 400", bad, w2.Code)
		}
	}
}

func TestProfileCrashRecoveryBetweenManifestAndMeta(t *testing.T) {
	s, dir := testProfileServer(t, 8<<20, 60*time.Second)
	ts := httptest.NewServer(s.handler())
	defer ts.Close()
	ctx := context.Background()

	ws, err := webstore.OpenOrCreate(ctx, webstore.Options{
		BaseURL: ts.URL + "/profile/v1", Token: testProfileToken,
		Passphrase: "crash-recovery-passphrase", Iterations: webstore.MinIterations, SaveDelay: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = ws.Put("prefs.json", []byte(`{"theme":"dark"}`))
	if err := ws.Flush(); err != nil {
		t.Fatal(err)
	}
	_ = ws.Close()

	// Simulate crash AFTER manifest.bin reached seq=2 and BEFORE meta.json updated (still seq=1).
	metaPath := filepath.Join(dir, "meta.json")
	rawMeta, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatal(err)
	}
	var m webstore.Meta
	if err := json.Unmarshal(rawMeta, &m); err != nil {
		t.Fatal(err)
	}
	if m.Seq != 2 {
		t.Fatalf("meta.Seq = %d, want 2", m.Seq)
	}
	m.Seq = 1
	staleMeta, _ := json.Marshal(m)
	if err := os.WriteFile(metaPath, staleMeta, 0o600); err != nil {
		t.Fatal(err)
	}

	// Reopening profileStore must automatically roll meta.Seq forward to 2!
	ps2, err := newProfileStore(dir, 8<<20, 60*time.Second)
	if err != nil {
		t.Fatalf("newProfileStore crash recovery failed: %v", err)
	}
	if ps2.meta.Seq != 2 {
		t.Fatalf("recovered meta.Seq = %d, want 2", ps2.meta.Seq)
	}
}

func TestProfileStoreEndToEndEncryptedFullProfile(t *testing.T) {
	s, dir := testProfileServer(t, 8<<20, 60*time.Second)
	ts := httptest.NewServer(s.handler())
	defer ts.Close()

	baseURL := ts.URL + "/profile/v1"
	ctx := context.Background()
	const passphrase = "ipad-safari-secret-passphrase"

	// 1. Create encrypted profile and save prefs, permissions, cookies, HSTS, bookmarks, history, session, localStorage.
	ws, err := webstore.OpenOrCreate(ctx, webstore.Options{
		BaseURL:     baseURL,
		Token:       testProfileToken,
		Passphrase:  passphrase,
		DeviceLabel: "iPad Safari",
		Iterations:  webstore.MinIterations,
		SaveDelay:   50 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("OpenOrCreate: %v", err)
	}
	prof, err := profile.OpenStore(ws, 20*time.Millisecond)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}

	if err := prof.Prefs().Update(func(p *profile.Prefs) {
		p.Theme = profile.ThemeDark
		p.ForcedDark = true
		p.ShowBookmarksBar = true
	}); err != nil {
		t.Fatal(err)
	}
	if err := prof.Prefs().SetSite("secret-bank.example", profile.SiteSettings{JavaScript: profile.ToggleAllow}); err != nil {
		t.Fatal(err)
	}
	if err := prof.Prefs().SetExtra("mediaPermissions", []byte(`{"https://secret-bank.example":{"camera":"block"}}`)); err != nil {
		t.Fatal(err)
	}

	prof.Cookies().Import([]netload.Cookie{
		{Name: "auth_session", Value: "super-secret-cookie-value", Domain: "secret-bank.example", Path: "/", Persistent: true, Secure: true, Expires: time.Now().Add(48 * time.Hour)},
		{Name: "ephemeral", Value: "must-not-persist", Domain: "secret-bank.example", Path: "/", Persistent: false},
	})
	bankURL, _ := url.Parse("https://secret-bank.example/")
	prof.Cookies().SetCookies(bankURL, []*http.Cookie{{
		Name:    "remember_me",
		Value:   "canary-cookie-token",
		Path:    "/",
		Expires: time.Now().Add(48 * time.Hour),
		Secure:  true,
	}})
	prof.HSTS().ProcessHeader(bankURL, []string{"max-age=86400; includeSubDomains"})

	if _, err := prof.Bookmarks().Add("https://secret-bank.example/vault", "Private Bank Portal"); err != nil {
		t.Fatal(err)
	}
	prof.History().Add("https://secret-bank.example/vault", "Private Bank Portal", time.Now())
	if err := prof.SaveSessionState(profile.SessionState{
		Windows: []profile.SessionWindow{{
			Session: profile.Session{Tabs: []profile.SessionTab{{URL: "https://secret-bank.example/vault", Title: "Private Bank Portal"}}},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := prof.LocalStorage("https://secret-bank.example").Set("account_hint", "vault-42"); err != nil {
		t.Fatal(err)
	}
	v1 := vault.OpenStore(prof.Store(), vault.Options{Protector: ws})
	if err := v1.SaveLogin("https://secret-bank.example", "alice-bank", "ultra-secret-login-pw", false); err != nil {
		t.Fatalf("vault.SaveLogin: %v", err)
	}
	v1.Close()
	if err := prof.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if err := prof.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// 2. Verify server disk contains ZERO plaintext strings, ZERO logical filenames,
	//    and all object files are bucket-padded (header + power-of-two + tag).
	forbidden := []string{
		"prefs.json", "cookies.json", "hsts.json", "bookmarks.json", "history.jsonl", "session.json", "localstorage", "passwords.vault",
		"secret-bank.example", "canary-cookie-token", "Private Bank Portal", "vault-42", "alice-bank", "ultra-secret-login-pw",
		"mediaPermissions", passphrase,
	}
	var objectCount int
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		for _, f := range forbidden {
			if strings.Contains(rel, f) {
				t.Errorf("server filename %q leaks %q", rel, f)
			}
		}
		if strings.HasPrefix(rel, "objects"+string(filepath.Separator)) {
			objectCount++
			base := strings.TrimSuffix(filepath.Base(rel), ".bin")
			if !webstore.ValidHexID(base) {
				t.Errorf("non-opaque object filename %q", rel)
			}
		}
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		for _, f := range forbidden {
			if bytes.Contains(data, []byte(f)) {
				t.Errorf("server file %q leaks plaintext %q", rel, f)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("WalkDir: %v", err)
	}
	if objectCount < 8 {
		t.Fatalf("objectCount = %d, want >= 8 (prefs, cookies, hsts, bookmarks, history, session, localstorage, passwords.vault)", objectCount)
	}

	// 3. Simulate wasmdemo server restart by reopening profileStore from disk!
	ps2, err := newProfileStore(dir, 8<<20, 60*time.Second)
	if err != nil {
		t.Fatalf("reopen profileStore: %v", err)
	}
	s2 := testServer(t)
	s2.profileToken = testProfileToken
	s2.profile = ps2
	ts2 := httptest.NewServer(s2.handler())
	defer ts2.Close()
	baseURL2 := ts2.URL + "/profile/v1"

	// Wrong passphrase must fail without acquiring or holding a lease.
	if _, err := webstore.Open(ctx, webstore.Options{
		BaseURL: baseURL2, Token: testProfileToken, Passphrase: "wrong-passphrase-attempt",
	}); !errors.Is(err, webstore.ErrWrongPassphrase) {
		t.Fatalf("wrong passphrase = %v, want ErrWrongPassphrase", err)
	}

	// Correct passphrase unlocks and restores every store.
	ws2, err := webstore.Open(ctx, webstore.Options{
		BaseURL: baseURL2, Token: testProfileToken, Passphrase: passphrase, DeviceLabel: "iPad Safari",
	})
	if err != nil {
		t.Fatalf("reopen webstore: %v", err)
	}
	prof2, err := profile.OpenStore(ws2, 20*time.Millisecond)
	if err != nil {
		t.Fatalf("reopen OpenStore: %v", err)
	}
	defer prof2.Close()

	if got := prof2.Prefs().Get(); got.Theme != profile.ThemeDark || !got.ForcedDark || !got.ShowBookmarksBar {
		t.Fatalf("restored prefs = %+v", got)
	}
	if ss, ok := prof2.Prefs().Site("secret-bank.example"); !ok || ss.JavaScript != profile.ToggleAllow {
		t.Fatalf("restored site = %+v, ok=%v", ss, ok)
	}
	if raw := prof2.Prefs().Extra("mediaPermissions"); !strings.Contains(string(raw), "secret-bank.example") {
		t.Fatalf("restored mediaPermissions = %q", string(raw))
	}
	foundCookie := false
	for _, c := range prof2.Cookies().All() {
		if c.Name == "ephemeral" {
			t.Errorf("session cookie persisted unexpectedly")
		}
		if c.Name == "remember_me" && c.Value == "canary-cookie-token" {
			foundCookie = true
		}
	}
	if !foundCookie {
		t.Fatalf("restored cookies missing remember_me: %+v", prof2.Cookies().All())
	}
	if !prof2.HSTS().ShouldUpgrade("sub.secret-bank.example") {
		t.Fatal("restored HSTS missing secret-bank.example")
	}
	foundBM := false
	for _, bm := range prof2.Bookmarks().List() {
		if bm.URL == "https://secret-bank.example/vault" && bm.Title == "Private Bank Portal" {
			foundBM = true
		}
	}
	if !foundBM {
		t.Fatalf("restored bookmarks missing saved item: %+v", prof2.Bookmarks().List())
	}
	if len(prof2.History().Visits()) != 1 || prof2.History().Visits()[0].URL != "https://secret-bank.example/vault" {
		t.Fatalf("restored history = %+v", prof2.History().Visits())
	}
	if st := prof2.LoadSessionState(); len(st.Windows) != 1 || len(st.Windows[0].Tabs) != 1 || st.Windows[0].Tabs[0].URL != "https://secret-bank.example/vault" {
		t.Fatalf("restored session = %+v", st)
	}
	if val, ok := prof2.LocalStorage("https://secret-bank.example").Get("account_hint"); !ok || val != "vault-42" {
		t.Fatalf("restored localStorage = %q, %v", val, ok)
	}
	v2 := vault.OpenStore(prof2.Store(), vault.Options{Protector: ws2})
	defer v2.Close()
	if logins := v2.Logins(); len(logins) != 1 || logins[0].Username != "alice-bank" || logins[0].Password != "ultra-secret-login-pw" {
		t.Fatalf("restored vault logins = %+v", logins)
	}
}

func TestWebProfileStaleGC(t *testing.T) {
	s, _ := testProfileServer(t, defaultProfileQuota, defaultLeaseTTL)
	ps := s.profile
	ps.initialized = true
	ps.meta.Seq = 2
	ps.lease = &leaseRecord{LeaseID: strings.Repeat("a", 32), ExpiresAt: time.Now().Add(time.Minute)}
	id := strings.Repeat("b", 32)
	ps.objSizes[id] = 12
	req := httptest.NewRequest(http.MethodPost, "/gc", strings.NewReader(`{"expectedSeq":1,"keepBlobs":[]}`))
	req.Header.Set("X-Lease-ID", ps.lease.LeaseID)
	w := httptest.NewRecorder()
	ps.handleGC(w, req)
	if w.Code != http.StatusConflict || ps.objSizes[id] != 12 {
		t.Fatalf("stale GC: status %d, objects %v", w.Code, ps.objSizes)
	}
}

func TestProfileBootParameters(t *testing.T) {
	s, _ := testProfileServer(t, defaultProfileQuota, defaultLeaseTTL)
	h := s.handler()
	for _, q := range []string{"wasm=other.wasm", "args=-private", "url=-private", "url=x&%77asm=other", "proxy=wss://example.test", "token=other", "env=HOME=x"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/?"+q, nil))
		if w.Code != http.StatusBadRequest {
			t.Errorf("%q: %d", q, w.Code)
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/?url=https://example.test/", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("start URL: %d", w.Code)
	}
}

func TestProfileConcurrentReads(t *testing.T) {
	s, dir := testProfileServer(t, defaultProfileQuota, defaultLeaseTTL)
	ps := s.profile
	ps.initialized = true
	id := strings.Repeat("a", 32)
	ps.objSizes[id] = 1
	for _, path := range []string{ps.objectPath(id), filepath.Join(dir, "manifest.bin")} {
		if err := os.WriteFile(path, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	lock, ok := any(&ps.mu).(interface {
		RLock()
		RUnlock()
	})
	if !ok {
		t.Fatal("profile reads require a shared lock")
	}
	lock.RLock()
	defer lock.RUnlock()
	done := make(chan bool, 1)
	go func() {
		a, b := httptest.NewRecorder(), httptest.NewRecorder()
		ps.handleGetManifest(a, nil)
		ps.handleGetObject(b, nil, id)
		done <- a.Body.String() == "x" && b.Body.String() == "x"
	}()
	select {
	case ok := <-done:
		if !ok {
			t.Fatal("concurrent read failed")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("reader blocked another reader")
	}
}

func TestProfileStagedObjectMissing(t *testing.T) {
	s, _ := testProfileServer(t, defaultProfileQuota, defaultLeaseTTL)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/commit") {
			s.profile.mu.Lock()
			clear(s.profile.objSizes)
			s.profile.mu.Unlock()
		}
		s.profileHandler(w, r)
	}))
	defer ts.Close()
	ws, err := webstore.Create(context.Background(), webstore.Options{BaseURL: ts.URL + "/profile/v1", Token: testProfileToken, Passphrase: "a long test passphrase", SaveDelay: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	if err := ws.Put("large", make([]byte, 300<<10)); err != nil {
		t.Fatal(err)
	}
	if err := ws.Flush(); !errors.Is(err, webstore.ErrConflict) {
		t.Fatalf("missing object: %v", err)
	}
}

func TestProfileMetadataWriteFailure(t *testing.T) {
	s, _ := testProfileServer(t, defaultProfileQuota, defaultLeaseTTL)
	ts := httptest.NewServer(s.handler())
	defer ts.Close()
	ws, err := webstore.Create(context.Background(), webstore.Options{BaseURL: ts.URL + "/profile/v1", Token: testProfileToken, Passphrase: "a long test passphrase", SaveDelay: time.Hour, RetryBase: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	// Let the manifest replacement succeed but block the metadata rename.
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "meta.json"), 0700); err != nil {
		t.Fatal(err)
	}
	ps := s.profile
	ps.mu.Lock()
	ps.dir = dir
	ps.mu.Unlock()
	if err := ws.Put("large", make([]byte, 300<<10)); err != nil {
		t.Fatal(err)
	}
	if err := ws.Flush(); !errors.Is(err, webstore.ErrUnreachable) {
		t.Fatalf("metadata failure: %v", err)
	}
	if err := ws.Flush(); err != nil {
		t.Fatalf("reconcile published manifest: %v", err)
	}
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if ps.meta.Seq != 2 || len(ps.objSizes) != 1 {
		t.Fatal("published revision or object lost")
	}
}
