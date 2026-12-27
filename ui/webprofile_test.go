package ui

import (
	"bytes"
	"errors"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"browser/engine"
	"browser/profile"
	"browser/profile/vault"
)

type uiFakeWebProfile struct {
	syncCalls atomic.Int32
	syncErr   atomic.Bool
}

func (f *uiFakeWebProfile) State() engine.WebProfileState {
	return engine.WebProfileState{Available: true, Unlocked: true}
}
func (f *uiFakeWebProfile) Refresh() engine.WebProfileState { return f.State() }
func (f *uiFakeWebProfile) Create(string, string) error     { return nil }
func (f *uiFakeWebProfile) Unlock(string, string, bool) error {
	return nil
}
func (f *uiFakeWebProfile) ContinueTemporary() {}
func (f *uiFakeWebProfile) SyncNow() error {
	f.syncCalls.Add(1)
	if f.syncErr.Load() {
		return errors.New("still offline")
	}
	return nil
}
func (f *uiFakeWebProfile) Lock() error { return nil }

type uiMemBlobStore struct {
	mu    sync.Mutex
	blobs map[string][]byte
}

func (m *uiMemBlobStore) Get(key string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.blobs[key]
	if !ok {
		return nil, nil
	}
	return bytes.Clone(b), nil
}

func (m *uiMemBlobStore) Put(key string, data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.blobs == nil {
		m.blobs = map[string][]byte{}
	}
	m.blobs[key] = bytes.Clone(data)
	return nil
}

func (m *uiMemBlobStore) Delete(key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.blobs, key)
	return nil
}

func (m *uiMemBlobStore) List(prefix string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for k := range m.blobs {
		if strings.HasPrefix(k, prefix) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out, nil
}

func (m *uiMemBlobStore) Flush() error { return nil }
func (m *uiMemBlobStore) Close() error { return nil }

func TestWebProfileNoticeBarAndReopen(t *testing.T) {
	host := &uiFakeWebProfile{}
	noticeCh := make(chan WebProfileNotice, 4)
	reopenCh := make(chan struct{}, 1)

	h := startTabs(t, Config{
		Profile:          profile.OpenInMemory(),
		WebProfile:       host,
		WebProfileNotice: noticeCh,
		WebProfileReopen: reopenCh,
	}, false)

	// Offline notice shows bar.
	noticeCh <- WebProfileNotice{State: "offline"}
	h.waitFor("offline bar shown", func() bool {
		return h.b.sbar != nil && h.b.sbar.kind == sessionBarWebProfile && h.b.sbar.wpState == "offline"
	})

	// Clicking "Retry now" triggers SyncNow and hides bar on success.
	h.on(func() { h.b.sessionBarAction("sessbarbtn") })
	h.waitFor("offline bar hidden after retry", func() bool { return h.b.sbar == nil })
	if host.syncCalls.Load() != 1 {
		t.Fatalf("SyncNow called %d times, want 1", host.syncCalls.Load())
	}

	// Lease-lost notice shows bar and clicking button opens about:webprofile.
	noticeCh <- WebProfileNotice{State: "lease-lost"}
	h.waitFor("lease-lost bar shown", func() bool {
		return h.b.sbar != nil && h.b.sbar.kind == sessionBarWebProfile && h.b.sbar.wpState == "lease-lost"
	})
	h.on(func() { h.b.sessionBarAction("sessbarbtn") })
	h.waitFor("about:webprofile tab opened", func() bool {
		for _, tab := range h.b.tabs {
			if tab.url == "about:webprofile" {
				return true
			}
		}
		return false
	})

	// Signaling WebProfileReopen ends Run with ErrReopenProfile.
	reopenCh <- struct{}{}
	select {
	case err := <-h.done:
		h.done <- nil
		if !errors.Is(err, ErrReopenProfile) {
			t.Fatalf("Run returned %v, want ErrReopenProfile", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("WebProfileReopen did not end the run")
	}
}

func TestRemoteProfileSavesAndRestoresSession(t *testing.T) {
	store := &uiMemBlobStore{}
	srv, _ := sessionServer(t)
	defer srv.Close()

	prof1, err := profile.OpenStore(store, 20*time.Millisecond)
	if err != nil {
		t.Fatalf("OpenStore 1: %v", err)
	}
	_ = prof1.Prefs().Update(func(p *profile.Prefs) { p.StartupMode = profile.StartupRestore })

	h1 := startTabs(t, Config{Profile: prof1, Home: srv.URL + "/remote-tab"}, false)
	h1.waitFor("remote-tab loaded", func() bool { return h1.b.cur().title == "T/remote-tab" })
	h1.stop()
	_ = prof1.Close()

	// Verify session.json was persisted to the remote BlobStore.
	raw, _ := store.Get("session.json")
	if len(raw) == 0 || !strings.Contains(string(raw), "/remote-tab") {
		t.Fatalf("remote session.json missing saved tab: %q", string(raw))
	}

	// Reopen from the same BlobStore and confirm StartupRestore restores the tab.
	prof2, err := profile.OpenStore(store, 20*time.Millisecond)
	if err != nil {
		t.Fatalf("OpenStore 2: %v", err)
	}
	defer prof2.Close()
	h2 := startTabs(t, Config{Profile: prof2}, false)
	h2.waitFor("restored remote-tab", func() bool {
		for _, tab := range h2.b.tabs {
			if strings.HasSuffix(tab.url, "/remote-tab") {
				return true
			}
		}
		return false
	})
}

func TestWebProfileRemoteVaultRelease(t *testing.T) {
	p, err := profile.OpenStore(&uiMemBlobStore{}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	b := &Browser{prof: p}
	v := b.vault()
	releaseVault(nil, p)
	if state, _ := v.State(); state != vault.StateDisabled {
		t.Fatalf("released vault state %v", state)
	}
}
