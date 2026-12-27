package download

import (
	"bytes"
	"net/http/httptest"
	"os"
	"testing"
)

func TestSuspendAndWake(t *testing.T) {
	dir := t.TempDir()
	store := new(memStore)
	fs := &fileServer{data: payload(1 << 20), name: "background.iso", ranges: true, slow: make(chan struct{})}
	srv := httptest.NewServer(fs)
	defer srv.Close()
	defer close(fs.slow)
	cfg := func(c *Config) { c.Store = store }
	m, _ := newTestManager(t, dir, cfg)
	defer m.Close()
	m.Start(Request{URL: mustParse(t, srv.URL), UserInitiated: true})
	id := lastID(m)
	waitItem(t, m, id, func(it Item) bool { return it.Received == 1<<19 })
	m.Suspend()
	if it, _ := m.Get(id); it.State != StatePaused {
		t.Fatalf("suspended: %+v", it)
	}
	// Simulate process loss without allowing Close to flush the list again.
	restored := NewManager(Config{Store: store})
	it, ok := restored.Get(id)
	if !ok || it.State != StateFailed || !it.CanResume || it.Received != 1<<19 {
		t.Fatalf("checkpoint: %+v", it)
	}
	restored.Close()
	m.Wake()
	it = waitItem(t, m, id, finished)
	if it.State != StateComplete || fs.gotRange.Load() != "bytes=524288-" || fs.gotIf.Load() != `"v1"` {
		t.Fatalf("wake: %+v range=%v", it, fs.gotRange.Load())
	}
	got, _ := os.ReadFile(it.Path)
	if !bytes.Equal(got, fs.data) {
		t.Fatal("corrupt resumed file")
	}
}

func TestWakeLeavesUserPause(t *testing.T) {
	fs := &fileServer{data: payload(1 << 20), name: "pause.iso", ranges: true, slow: make(chan struct{})}
	srv := httptest.NewServer(fs)
	defer srv.Close()
	defer close(fs.slow)
	m, _ := newTestManager(t, t.TempDir(), nil)
	defer m.Close()
	m.Start(Request{URL: mustParse(t, srv.URL), UserInitiated: true})
	id := lastID(m)
	waitItem(t, m, id, func(it Item) bool { return it.Received > 0 })
	if err := m.Pause(id); err != nil {
		t.Fatal(err)
	}
	m.Suspend()
	m.Wake()
	if it, _ := m.Get(id); it.State != StatePaused {
		t.Fatalf("user pause lost: %+v", it)
	}
}
