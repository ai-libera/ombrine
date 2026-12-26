package secfetch

import (
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"browser/netload"
)

// AUTH-03: a cached permission for an anonymous unsafe request must not
// authorize sending the same request with credentials. Check the server's
// observed writes, not just the final CORS error (which would be too late).
func TestFrontierPreflightCredentialEscalation(t *testing.T) {
	var allowCredentials atomic.Bool
	b := newSite(t, func(_ *site, w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", r.Header.Get("Origin"))
		if allowCredentials.Load() {
			w.Header().Set("Access-Control-Allow-Credentials", "true")
		}
		w.Header().Set("Access-Control-Allow-Methods", "PUT")
		w.Header().Set("Access-Control-Allow-Headers", "x-frontier")
		w.Header().Set("Access-Control-Max-Age", "600")
	})
	a := newSite(t, func(_ *site, _ http.ResponseWriter, _ *http.Request) {})
	l := netload.NewLoader()
	defer l.CloseIdleConnections()
	req := Request{URL: mustURL(t, b.URL+"/write"), Initiator: mustURL(t, a.URL),
		TopLevel: mustURL(t, a.URL), Origin: originOf(t, a.URL), Mode: CORS,
		Method: "PUT", Credentials: CredOmit, Header: http.Header{"X-Frontier": {"1"}}, UnsafeHeaders: []string{"x-frontier"}}
	count := func(method string) int {
		n := 0
		for _, r := range b.log() {
			if strings.HasPrefix(r, method+" /write ") {
				n++
			}
		}
		return n
	}
	for i := 0; i < 2; i++ {
		if _, err := fetch(t, l, req); err != nil {
			t.Fatal(err)
		}
	}
	if count("OPTIONS") != 1 || count("PUT") != 2 {
		t.Fatalf("anonymous preflight not cached: %v", b.log())
	}
	req.Credentials = CredInclude
	if _, err := fetch(t, l, req); !IsPolicyError(err) {
		t.Fatalf("credential escalation accepted: %v", err)
	}
	if count("OPTIONS") != 2 || count("PUT") != 2 {
		t.Fatalf("credential escalation sent a write or reused anonymous permission: %v", b.log())
	}
	// A refused preflight must not poison future attempts; a fresh explicit
	// grant permits the request and is cached in its own credentials mode.
	allowCredentials.Store(true)
	for i := 0; i < 2; i++ {
		if _, err := fetch(t, l, req); err != nil {
			t.Fatal(err)
		}
	}
	if count("OPTIONS") != 3 || count("PUT") != 4 {
		t.Fatalf("explicit credential grant not cached: %v", b.log())
	}
}
