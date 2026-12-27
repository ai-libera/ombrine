package engine

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRestoreLoadLimit(t *testing.T) {
	t.Parallel()
	entered := make(chan struct{}, 6)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		entered <- struct{}{}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)
	start := func() *testPage {
		p := newTestPage(t, false)
		p.RestoreHistory([]SessionEntry{{URL: srv.URL + "/"}}, 0)
		return p
	}
	wait := func() {
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("restore stalled")
		}
	}
	first := start()
	wait()
	for i := 1; i < 4; i++ {
		start()
		wait()
	}
	start()
	select {
	case <-entered:
		t.Fatal("fifth simultaneous load")
	case <-time.After(200 * time.Millisecond):
	}
	first.Close()
	wait()
}
