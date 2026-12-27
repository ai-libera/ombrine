package profile

import (
	"bytes"
	"errors"
	"net/http"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"browser/netload"
	"browser/profile/webstore"
)

type memBlobStore struct {
	mu      sync.Mutex
	blobs   map[string][]byte
	flushes int
	closed  bool
}

func newMemBlobStore() *memBlobStore {
	return &memBlobStore{blobs: map[string][]byte{}}
}

func (m *memBlobStore) Get(key string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.blobs[key]
	if !ok {
		return nil, nil
	}
	return bytes.Clone(b), nil
}

func (m *memBlobStore) Put(key string, data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.blobs[key] = bytes.Clone(data)
	return nil
}

func (m *memBlobStore) Delete(key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.blobs, key)
	return nil
}

func (m *memBlobStore) List(prefix string) ([]string, error) {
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

func (m *memBlobStore) Flush() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.flushes++
	return nil
}

func (m *memBlobStore) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	return nil
}

func TestOpenStoreNilError(t *testing.T) {
	if _, err := OpenStore(nil, time.Second); err == nil {
		t.Fatal("OpenStore(nil) succeeded, want error")
	}
}

func TestOpenStoreRoundTrip(t *testing.T) {
	store := newMemBlobStore()
	p, err := OpenStore(store, 20*time.Millisecond)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	if !p.Remote() || !p.Persistent() {
		t.Fatalf("Remote=%v Persistent=%v, want true/true", p.Remote(), p.Persistent())
	}
	if p.Dir() != "" {
		t.Fatalf("Dir() = %q, want empty", p.Dir())
	}

	// Prefs, site overrides and SetExtra permissions.
	if err := p.Prefs().Update(func(pr *Prefs) {
		pr.Theme = ThemeDark
		pr.ShowBookmarksBar = true
	}); err != nil {
		t.Fatalf("Prefs.Update: %v", err)
	}
	if err := p.Prefs().SetSite("example.com", SiteSettings{JavaScript: ToggleBlock, Zoom: 1.25}); err != nil {
		t.Fatalf("Prefs.SetSite: %v", err)
	}
	if err := p.Prefs().SetExtra("notificationPermissions", []byte(`{"https://example.com":"allow"}`)); err != nil {
		t.Fatalf("Prefs.SetExtra: %v", err)
	}

	// Persistent cookie + session cookie (only persistent must survive).
	future := time.Now().Add(24 * time.Hour)
	p.Cookies().Import([]netload.Cookie{
		{Name: "sid", Value: "persist-val", Domain: "example.com", Path: "/", Persistent: true, Expires: future, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode},
		{Name: "tmp", Value: "session-only", Domain: "example.com", Path: "/", Persistent: false},
	})
	p.cookieSaver.mark()

	// HSTS entry.
	p.HSTS().ProcessHeader(mustURL(t, "https://strict.example/"), []string{"max-age=86400; includeSubDomains"})

	// Bookmarks folder + bookmark.
	folder, err := p.Bookmarks().AddFolder(BarFolderID, -1, "Reading")
	if err != nil {
		t.Fatalf("AddFolder: %v", err)
	}
	if _, err := p.Bookmarks().AddIn(folder.ID, -1, "https://example.com/article", "Example Article"); err != nil {
		t.Fatalf("AddIn: %v", err)
	}

	// Browsing history + typed count.
	p.History().MarkTyped("https://example.com/article")
	p.History().Add("https://example.com/article", "Example Article", time.Now().Truncate(time.Millisecond))

	// Session state.
	if err := p.SaveSessionState(SessionState{
		Windows: []SessionWindow{{
			Session: Session{
				Tabs:   []SessionTab{{URL: "https://example.com/article", Title: "Example Article", Pinned: true}},
				Active: 0,
			},
		}},
	}); err != nil {
		t.Fatalf("SaveSessionState: %v", err)
	}

	// Favicons.
	pix := bytes.Repeat([]byte{0x10, 0x20, 0x30, 0xff}, FaviconSize*FaviconSize)
	p.Favicons().Put("https://example.com", pix)

	// localStorage.
	ls := p.LocalStorage("https://example.com")
	if err := ls.Set("theme", "midnight"); err != nil {
		t.Fatalf("localStorage.Set: %v", err)
	}

	if err := p.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if err := p.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !store.closed || store.flushes == 0 {
		t.Fatalf("store closed=%v flushes=%d", store.closed, store.flushes)
	}

	// Reopen from the same BlobStore.
	store.closed = false
	p2, err := OpenStore(store, 20*time.Millisecond)
	if err != nil {
		t.Fatalf("reopen OpenStore: %v", err)
	}
	defer p2.Close()

	gotPrefs := p2.Prefs().Get()
	if gotPrefs.Theme != ThemeDark || !gotPrefs.ShowBookmarksBar {
		t.Fatalf("reopened prefs = %+v", gotPrefs)
	}
	if ss, ok := p2.Prefs().Site("example.com"); !ok || ss.JavaScript != ToggleBlock || ss.Zoom != 1.25 {
		t.Fatalf("reopened site settings = %+v, ok=%v", ss, ok)
	}
	if raw := p2.Prefs().Extra("notificationPermissions"); !strings.Contains(string(raw), "example.com") {
		t.Fatalf("reopened Extra = %q", string(raw))
	}

	cookies := p2.Cookies().All()
	if len(cookies) != 1 || cookies[0].Name != "sid" || cookies[0].Value != "persist-val" {
		t.Fatalf("reopened cookies = %+v, want only persistent sid", cookies)
	}

	if !p2.HSTS().ShouldUpgrade("sub.strict.example") {
		t.Fatal("reopened HSTS missing strict.example")
	}

	bms := p2.Bookmarks().All()
	foundFolder, foundItem := false, false
	for _, bm := range bms {
		if bm.Folder && bm.Title == "Reading" {
			foundFolder = true
		}
		if !bm.Folder && bm.URL == "https://example.com/article" && bm.Title == "Example Article" && bm.Parent == folder.ID {
			foundItem = true
		}
	}
	if !foundFolder || !foundItem {
		t.Fatalf("reopened bookmarks missing expected entries: %+v", bms)
	}

	visits := p2.History().Visits()
	if len(visits) != 1 || visits[0].URL != "https://example.com/article" || visits[0].Title != "Example Article" {
		t.Fatalf("reopened history = %+v", visits)
	}

	sess := p2.LoadSessionState()
	if len(sess.Windows) != 1 || len(sess.Windows[0].Tabs) != 1 || sess.Windows[0].Tabs[0].URL != "https://example.com/article" || !sess.Windows[0].Tabs[0].Pinned {
		t.Fatalf("reopened session = %+v", sess)
	}

	if gotPix := p2.Favicons().Get("https://example.com"); !bytes.Equal(gotPix, pix) {
		t.Fatalf("reopened favicon mismatch (len=%d)", len(gotPix))
	}

	if gotVal, ok := p2.LocalStorage("https://example.com").Get("theme"); !ok || gotVal != "midnight" {
		t.Fatalf("reopened localStorage = %q, %v; want midnight, true", gotVal, ok)
	}
}

func TestOpenStoreCorruptDoesNotOverwrite(t *testing.T) {
	store := newMemBlobStore()
	orig := []byte("not-valid-json{{{")
	for _, k := range []string{"prefs.json", "bookmarks.json", "cookies.json", "hsts.json", "history.jsonl"} {
		_ = store.Put(k, orig)
	}

	p, err := OpenStore(store, 20*time.Millisecond)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	// Mutations must stay in memory and never clobber the corrupt remote blobs.
	_ = p.Prefs().Update(func(pr *Prefs) { pr.Theme = ThemeDark })
	_, _ = p.Bookmarks().Add("https://example.org", "Org")
	p.Cookies().Import([]netload.Cookie{{Name: "a", Value: "b", Domain: "example.org", Path: "/", Persistent: true, Expires: time.Now().Add(time.Hour)}})
	p.HSTS().ProcessHeader(mustURL(t, "https://corrupt.example/"), []string{"max-age=86400"})
	p.History().Add("https://example.org", "Org", time.Now())
	_ = p.Flush()
	_ = p.Close()

	for _, key := range []string{"prefs.json", "bookmarks.json", "cookies.json", "hsts.json", "history.jsonl"} {
		got, _ := store.Get(key)
		if !bytes.Equal(got, orig) {
			t.Errorf("%s was overwritten: got %q, want %q", key, got, orig)
		}
	}
}

type failingReadStore struct {
	*memBlobStore
	key string
	err error
}

func (s failingReadStore) Get(key string) ([]byte, error) {
	if key == s.key {
		return nil, s.err
	}
	return s.memBlobStore.Get(key)
}

func TestWebProfileCoreReadErrors(t *testing.T) {
	for _, key := range []string{"cookies.json", "hsts.json", "prefs.json", "bookmarks.json", "history.jsonl"} {
		for _, cause := range []error{webstore.ErrTampered, webstore.ErrUnreachable} {
			p, err := OpenStore(failingReadStore{newMemBlobStore(), key, cause}, time.Hour)
			if p != nil || !errors.Is(err, cause) {
				t.Errorf("%s: got profile=%t error=%v, want %v", key, p != nil, err, cause)
			}
			if p != nil {
				_ = p.Close()
			}
		}
	}
}

func TestWebProfileRemoteStorageQuota(t *testing.T) {
	p, err := OpenStore(newMemBlobStore(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	s := p.LocalStorage("https://example.com")
	if err := s.Set("a", "old"); err != nil {
		t.Fatal(err)
	}
	value := strings.Repeat("\x00", 3<<20)
	if err := s.Set("a", value); err != ErrQuotaExceeded {
		t.Fatalf("escaped value: %v", err)
	}
	if v, _ := s.Get("a"); v != "old" {
		t.Fatal("quota failure changed value")
	}
	if err := NewMemoryStorage("https://example.com").Set("a", value); err != nil {
		t.Fatal(err)
	}
}
