package mcp

import (
	"io"
	"net/http/httptest"
	"testing"
)

type frontierBody struct{ reads int }

func (b *frontierBody) Read([]byte) (int, error) { b.reads++; return 0, io.EOF }
func (b *frontierBody) Close() error             { return nil }

// TestHTTPRejectsBeforeReadingBody makes the pre-authentication boundary
// observable: hostile web requests cannot trigger RPC parsing or body reads.
func TestHTTPRejectsBeforeReadingBody(t *testing.T) {
	f := newFixture(t, Options{})
	h := f.srv.NewHTTPHandler(HTTPOptions{Token: testToken})
	defer h.CloseAll()
	for _, tc := range []struct {
		name, host, origin, token string
		status                    int
	}{
		{"missing token", "127.0.0.1:8080", "", "", 401},
		{"wrong token", "127.0.0.1:8080", "", "wrong", 401},
		{"web origin", "127.0.0.1:8080", "https://attacker.example", testToken, 403},
		{"opaque origin", "127.0.0.1:8080", "null", testToken, 403},
		{"rebinding host", "attacker.example:8080", "", testToken, 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := &frontierBody{}
			r := httptest.NewRequest("POST", "http://127.0.0.1:8080/mcp", body)
			r.Host = tc.host
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Accept", "application/json")
			if tc.token != "" {
				r.Header.Set("Authorization", "Bearer "+tc.token)
			}
			if tc.origin != "" {
				r.Header.Set("Origin", tc.origin)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.status {
				t.Fatalf("status %d, want %d", w.Code, tc.status)
			}
			if body.reads != 0 {
				t.Fatalf("read unauthorized body %d times", body.reads)
			}
			if len(h.Sessions()) != 0 {
				t.Fatal("unauthorized request created session")
			}
		})
	}
}
