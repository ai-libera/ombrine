package engine

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// RES-04: RedactDiagnostic strips URL userinfo, sensitive HTTP credential
// headers, terminal control sequences and bounds length.
func TestRedactDiagnostic(t *testing.T) {
	t.Parallel()
	in := "failed fetching https://alice:s3cr3t@bank.test/api?x=1\n" +
		"Authorization: Bearer topsecret123\n" +
		"Cookie: session=abc999\n" +
		"Set-Cookie: sid=xyz\n" +
		"Proxy-Authorization: Basic Zm9vOmJhcg==\n" +
		"Safe-Header: ok\n" +
		"\x1b]52;c;YWJj\x07"
	got := RedactDiagnostic(in)
	for _, secret := range []string{"alice", "s3cr3t", "topsecret123", "abc999", "sid=xyz", "Zm9vOmJhcg=="} {
		if strings.Contains(got, secret) {
			t.Errorf("RedactDiagnostic leaked secret %q in %q", secret, got)
		}
	}
	if !strings.Contains(got, "https://REDACTED@bank.test/api?x=1") {
		t.Errorf("expected redacted URL in %q", got)
	}
	if !strings.Contains(got, "Safe-Header: ok") {
		t.Errorf("expected safe header preserved in %q", got)
	}
	if strings.Contains(got, "\x1b") || strings.Contains(got, "\x07") {
		t.Errorf("expected terminal escapes stripped in %q", got)
	}
	huge := strings.Repeat("a", maxDiagnosticLen*2)
	if r := RedactDiagnostic(huge); len(r) > maxDiagnosticLen+64 {
		t.Errorf("RedactDiagnostic did not bound huge input: len=%d", len(r))
	}
}

// RES-04: repeated task panics on a document fail safely by replacing
// the potentially corrupted document with a static, opaque error page
// instead of reusing half-mutated state indefinitely.
func TestRepeatedDocumentPanicsFailSafely(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<!doctype html><title>live</title><p>ok</p>`))
	}))
	defer srv.Close()

	tp := newWebPage(t)
	tp.load(srv.URL + "/page")
	var initTitle string
	tp.do(func(d *Doc) { initTitle = d.Document().Title() })
	if initTitle != "live" {
		t.Fatalf("initial title = %q, want live", initTitle)
	}

	// Trigger maxDocPanics panics inside safely() on the loop goroutine.
	for i := 0; i < maxDocPanics; i++ {
		tp.do(func(d *Doc) {
			tp.safely("test-corrupt", func() {
				panic("simulated corruption with https://u:pw@secret.test/x")
			})
		})
	}

	// Wait for the crash error page to commit.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var failed, opaque, scripting bool
		tp.do(func(d *Doc) {
			if ds := tp.cur; ds != nil {
				failed = ds.failed
				opaque = ds.org.IsOpaque()
				scripting = ds.scripting
			}
		})
		if failed {
			if !opaque {
				t.Fatal("crash error page must have an opaque origin")
			}
			if scripting {
				t.Fatal("crash error page must not run scripts")
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("document did not fail safely to crash error page after repeated panics")
}
