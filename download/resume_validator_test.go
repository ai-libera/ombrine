package download

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

func TestResumeChangedValidator(t *testing.T) {
	fs := &fileServer{data: payload(1 << 20), name: "big.iso", ranges: true, cutAfter: 300 << 10}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "" {
			w.Header().Set("ETag", `"v2"`)
			w.Header().Set("Content-Range", "bytes 307200-1048575/1048576")
			w.WriteHeader(http.StatusPartialContent)
			w.Write(make([]byte, 1048576-307200))
			return
		}
		fs.ServeHTTP(w, r)
	}))
	defer srv.Close()
	m, _ := newTestManager(t, t.TempDir(), nil)
	m.Start(Request{URL: mustParse(t, srv.URL), UserInitiated: true})
	it := waitItem(t, m, lastID(m), finished)
	got, _ := os.ReadFile(it.Path)
	if it.State != StateComplete || fs.hits.Load() != 2 || !bytes.Equal(got, fs.data) {
		t.Fatalf("expected full restart after inconsistent 206, plain requests=%d state=%v", fs.hits.Load(), it.State)
	}
}
