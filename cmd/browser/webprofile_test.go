package main

import (
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"browser/profile"
	"browser/profile/webstore"
)

func TestValidateProfileEndpoint(t *testing.T) {
	good := []struct {
		raw, origin string
		wantURL     string
		wantSecure  bool
	}{
		{"/profile/v1", "http://127.0.0.1:8080", "http://127.0.0.1:8080/profile/v1", true},
		{"/profile/v1/", "http://localhost:8080", "http://localhost:8080/profile/v1", true},
		{"/profile/v1", "http://192.168.1.20:8080", "http://192.168.1.20:8080/profile/v1", false},
		{"/profile/v1", "https://192.168.1.20:8443", "https://192.168.1.20:8443/profile/v1", true},
		{"https://box.lan:8443/profile/v1", "https://box.lan:8443", "https://box.lan:8443/profile/v1", true},
	}
	for _, tc := range good {
		got, sec, err := validateProfileEndpoint(tc.raw, tc.origin)
		if err != nil || got != tc.wantURL || sec != tc.wantSecure {
			t.Errorf("validateProfileEndpoint(%q, %q) = (%q, %v, %v), want (%q, %v, nil)",
				tc.raw, tc.origin, got, sec, err, tc.wantURL, tc.wantSecure)
		}
	}

	bad := []struct{ raw, origin string }{
		{"", "http://127.0.0.1:8080"},
		{"/profile/v1", ""},
		{"http://evil.example/profile/v1", "http://127.0.0.1:8080"},
		{"https://127.0.0.1:8080/profile/v1", "http://127.0.0.1:8080"},
		{"http://127.0.0.1:9999/profile/v1", "http://127.0.0.1:8080"},
		{"http://user:pass@127.0.0.1:8080/profile/v1", "http://127.0.0.1:8080"},
		{"/profile/v1?x=1", "http://127.0.0.1:8080"},
		{"/profile/v1#frag", "http://127.0.0.1:8080"},
		{"/other/v1", "http://127.0.0.1:8080"},
	}
	for _, tc := range bad {
		if got, _, err := validateProfileEndpoint(tc.raw, tc.origin); err == nil {
			t.Errorf("validateProfileEndpoint(%q, %q) = %q, want error", tc.raw, tc.origin, got)
		}
	}
}

type ctrlFakeServer struct {
	mu          sync.Mutex
	token       string
	initialized bool
	meta        webstore.Meta
	manifest    []byte
	blobs       map[string][]byte
	leaseID     string
	leaseExp    time.Time
}

func newCtrlFakeServer(t *testing.T, token string) (*ctrlFakeServer, *httptest.Server) {
	t.Helper()
	f := &ctrlFakeServer{token: token, blobs: map[string][]byte{}}
	ts := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(ts.Close)
	return f, ts
}

func (f *ctrlFakeServer) serve(w http.ResponseWriter, r *http.Request) {
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Profile-Token")), []byte(f.token)) != 1 {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	sub := strings.TrimPrefix(r.URL.Path, "/profile/v1")
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now().UTC()

	switch {
	case sub == "/status" && r.Method == http.MethodGet:
		resp := map[string]any{"initialized": f.initialized, "quotaBytes": int64(8 << 20), "usedBytes": int64(len(f.manifest))}
		if f.initialized {
			m := f.meta
			resp["meta"] = &m
		}
		if f.leaseID != "" && now.Before(f.leaseExp) {
			resp["lease"] = map[string]any{"held": true, "expiresAt": f.leaseExp}
		} else {
			resp["lease"] = map[string]any{"held": false}
		}
		_ = json.NewEncoder(w).Encode(resp)

	case sub == "/init" && r.Method == http.MethodPost:
		var req struct {
			Meta        webstore.Meta `json:"meta"`
			LeaseID     string        `json:"leaseId"`
			ManifestB64 string        `json:"manifestB64"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.initialized = true
		f.meta = req.Meta
		f.manifest, _ = base64.StdEncoding.DecodeString(req.ManifestB64)
		f.leaseID = req.LeaseID
		f.leaseExp = now.Add(time.Minute)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"leaseId": f.leaseID, "expiresAt": f.leaseExp, "seq": f.meta.Seq, "quotaBytes": int64(8 << 20), "usedBytes": int64(len(f.manifest))})

	case sub == "/lease" && r.Method == http.MethodPost:
		var req struct {
			LeaseID string `json:"leaseId"`
			Force   bool   `json:"force"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if f.leaseID != "" && now.Before(f.leaseExp) && f.leaseID != req.LeaseID && !req.Force {
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "lease_held", "expiresAt": f.leaseExp})
			return
		}
		f.leaseID = req.LeaseID
		f.leaseExp = now.Add(time.Minute)
		_ = json.NewEncoder(w).Encode(map[string]any{"leaseId": f.leaseID, "expiresAt": f.leaseExp, "seq": f.meta.Seq, "quotaBytes": int64(8 << 20), "usedBytes": int64(len(f.manifest))})

	case sub == "/lease" && r.Method == http.MethodDelete:
		if r.Header.Get("X-Lease-ID") == f.leaseID {
			f.leaseID = ""
		}
		w.WriteHeader(http.StatusNoContent)

	case sub == "/manifest" && r.Method == http.MethodGet:
		_, _ = w.Write(f.manifest)

	case strings.HasPrefix(sub, "/objects/") && r.Method == http.MethodGet:
		id := strings.TrimPrefix(sub, "/objects/")
		b, ok := f.blobs[id]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write(b)

	case strings.HasPrefix(sub, "/objects/") && r.Method == http.MethodPut:
		id := strings.TrimPrefix(sub, "/objects/")
		b, _ := io.ReadAll(r.Body)
		f.blobs[id] = b
		w.WriteHeader(http.StatusCreated)

	case sub == "/commit" && r.Method == http.MethodPost:
		var req struct {
			ExpectedSeq uint64            `json:"expectedSeq"`
			NewSeq      uint64            `json:"newSeq"`
			ManifestB64 string            `json:"manifestB64"`
			Blobs       map[string]string `json:"blobs"`
			DeleteBlobs []string          `json:"deleteBlobs"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.ExpectedSeq != f.meta.Seq || req.NewSeq != f.meta.Seq+1 {
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "seq_conflict"})
			return
		}
		for id, b64 := range req.Blobs {
			b, _ := base64.StdEncoding.DecodeString(b64)
			f.blobs[id] = b
		}
		for _, id := range req.DeleteBlobs {
			delete(f.blobs, id)
		}
		f.manifest, _ = base64.StdEncoding.DecodeString(req.ManifestB64)
		f.meta.Seq = req.NewSeq
		f.leaseExp = now.Add(time.Minute)
		_ = json.NewEncoder(w).Encode(map[string]any{"seq": f.meta.Seq, "expiresAt": f.leaseExp, "quotaBytes": int64(8 << 20), "usedBytes": int64(len(f.manifest))})

	case sub == "/gc" && r.Method == http.MethodPost:
		_ = json.NewEncoder(w).Encode(map[string]any{"deleted": 0, "quotaBytes": int64(8 << 20), "usedBytes": int64(len(f.manifest))})
	}
}

func TestWebProfileControllerLifecycleAndMinSeqRollback(t *testing.T) {
	const tok = "ctrl-test-token"
	const pass = "correct-horse-battery-staple"
	fs, ts := newCtrlFakeServer(t, tok)

	ctrl := newWebProfileController(ts.URL+"/profile/v1", tok, true, "http://demo.test/", nil)
	ctrl.iterations = webstore.MinIterations
	initProf := profile.OpenInMemory()
	ctrl.SetManagedLoop(initProf)

	st := ctrl.Refresh()
	if !st.Available || st.Initialized || st.Unlocked {
		t.Fatalf("initial Refresh = %+v", st)
	}

	// Create initializes profile and signals reopen with origTarget.
	if err := ctrl.Create(pass, "Test iPad"); err != nil {
		t.Fatalf("Create: %v", err)
	}
	select {
	case <-ctrl.ReopenChan():
	case <-time.After(time.Second):
		t.Fatal("Create did not signal ReopenChan")
	}
	prof1, home1, ok := ctrl.TakePending()
	if !ok || prof1 == nil || !prof1.Remote() || home1 != "http://demo.test/" {
		t.Fatalf("TakePending = (%v, %q, %v)", prof1, home1, ok)
	}
	_ = initProf.Close()

	// Save a snapshot of seq 1 before committing seq 2.
	fs.mu.Lock()
	oldMeta := fs.meta
	oldMan := append([]byte(nil), fs.manifest...)
	fs.mu.Unlock()

	if err := prof1.Prefs().Update(func(p *profile.Prefs) { p.Theme = profile.ThemeDark }); err != nil {
		t.Fatal(err)
	}
	if err := ctrl.SyncNow(); err != nil {
		t.Fatalf("SyncNow: %v", err)
	}
	if ctrl.State().Seq != 2 {
		t.Fatalf("Seq after SyncNow = %d, want 2", ctrl.State().Seq)
	}

	// Lock queues temporary profile on about:webprofile and closes old profile after loop switches.
	if err := ctrl.Lock(); err != nil {
		t.Fatalf("Lock: %v", err)
	}
	select {
	case <-ctrl.ReopenChan():
	case <-time.After(time.Second):
		t.Fatal("Lock did not signal ReopenChan")
	}
	profTemp, homeLock, ok := ctrl.TakePending()
	if !ok || profTemp == nil || profTemp.Remote() || homeLock != webProfileURL {
		t.Fatalf("Lock TakePending = (%v, %q, %v)", profTemp, homeLock, ok)
	}
	_ = prof1.Close() // simulates main.go closing old profile after ui.Run returns

	// Hostile server rolls back to seq 1: controller's remembered minSeq=2 must reject Unlock!
	fs.mu.Lock()
	curMeta := fs.meta
	curMan := append([]byte(nil), fs.manifest...)
	fs.meta = oldMeta
	fs.manifest = oldMan
	fs.mu.Unlock()

	if err := ctrl.Unlock(pass, "Test iPad", false); !errors.Is(err, webstore.ErrRollback) {
		t.Fatalf("Unlock on rolled-back server = %v, want ErrRollback", err)
	}

	// Restore seq 2: Unlock succeeds and restores dark theme.
	fs.mu.Lock()
	fs.meta = curMeta
	fs.manifest = curMan
	fs.mu.Unlock()

	if err := ctrl.Unlock(pass, "Test iPad", false); err != nil {
		t.Fatalf("Unlock seq 2: %v", err)
	}
	prof2, _, ok := ctrl.TakePending()
	if !ok || prof2 == nil {
		t.Fatal("Unlock TakePending missing profile")
	}
	defer prof2.Close()
	_ = profTemp.Close()
	if prof2.Prefs().Get().Theme != profile.ThemeDark {
		t.Fatalf("reopened Theme = %v, want ThemeDark", prof2.Prefs().Get().Theme)
	}
}

func TestWebProfileLockedNotices(t *testing.T) {
	c := newWebProfileController("", "", true, "", nil)
	c.sendNotice("offline")
	c.hasPending = true
	c.TakePending()
	c.onStoreStatus(webstore.Status{State: webstore.StateOffline, Err: webstore.ErrUnreachable})
	select {
	case n := <-c.NoticeChan():
		t.Fatalf("locked session got %q", n.State)
	default:
	}
}

func TestWebProfileTamperedUnlock(t *testing.T) {
	fs, ts := newCtrlFakeServer(t, "token")
	c := newWebProfileController(ts.URL+"/profile/v1", "token", true, "", nil)
	const pass = "a long test passphrase"
	if err := c.Create(pass, ""); err != nil {
		t.Fatal(err)
	}
	if err := c.store.Put("prefs.json", []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if err := c.Lock(); err != nil {
		t.Fatal(err)
	}
	fs.mu.Lock()
	clear(fs.blobs)
	fs.mu.Unlock()
	if err := c.Unlock(pass, "", false); !errors.Is(err, webstore.ErrTampered) || c.Unlocked() {
		_ = c.Lock()
		t.Fatalf("unlock with missing prefs: %v", err)
	}
}
