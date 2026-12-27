package profile

import (
	"context"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"browser/netload"
)

func TestRootFilterLive(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Header().Set("Cache-Control", "no-store") }))
	defer s.Close()
	u, _ := url.Parse(s.URL)
	p := OpenInMemory()
	l := p.NewLoader()
	p.net.SetExtraRoots([]*x509.Certificate{s.Certificate()})
	for _, off := range []bool{false, true, false} {
		var raw []byte
		if off {
			raw = []byte(`{"all":true}`)
		}
		if err := p.Prefs().SetExtra("rootFilter", raw); err != nil {
			t.Fatal(err)
		}
		_, err := l.Fetch(context.Background(), netload.Request{URL: u})
		if (err != nil) != off {
			t.Fatalf("off=%v: %v", off, err)
		}
	}
}

func TestRootFilterPersistence(t *testing.T) {
	dir := t.TempDir()
	p, err := Open(Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("ab", 32)
	if err = p.SetRootEnabled(id, false); err != nil {
		t.Fatal(err)
	}
	if err = p.Close(); err != nil {
		t.Fatal(err)
	}
	p, err = Open(Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if p.RootFilter().Enabled(id) {
		t.Fatal("lost disabled root")
	}
	q := OpenPrivate(p.Prefs().Get(), nil)
	q.LinkRegular(p)
	defer q.Close()
	q.NewLoader()
	if q.RootFilter().Enabled(id) {
		t.Fatal("private ignored prefs")
	}
	if err = p.SetRootEnabled("", true); err != nil || !q.RootFilter().Enabled(id) {
		t.Fatal("private failed to update", err)
	}
	for _, raw := range []string{`{"ids":["bad"]}`, strings.Repeat(" ", maxExtraBytes+1), `{"ids":[` + strings.Repeat(`"abcdef",`, maxRootIDs) + `"x"]}`} {
		if f := parseRootFilter([]byte(raw)); !f.All || len(f.IDs) != 0 {
			t.Fatal("invalid list accepted")
		}
	}
}
