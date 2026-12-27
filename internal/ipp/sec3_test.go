package ipp

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"unicode/utf8"
)

// PS-7 (security review 3): job names carry no control characters, and
// "." / ".." are not printer names.
func TestSec3JobNameAndPrinterName(t *testing.T) {
	for _, n := range []string{".", ".."} {
		if validPrinterName(n) == nil {
			t.Errorf("printer name %q accepted", n)
		}
	}
	f, c := newFake(t)
	title := "é\x00\r\nattributes-charset\x1b[31m\u0085x\xff" + strings.Repeat("é", 5000)
	if _, err := c.PrintPDF(context.Background(), "office", []byte("%PDF-1.4\n"), JobOptions{Name: title, Copies: 1}); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	seen := false
	for _, r := range f.reqs {
		if r.Code != OpPrintJob {
			continue
		}
		seen = true
		n := r.Group(TagOperationGroup).String("job-name")
		if !utf8.ValidString(n) || len(n) > 255 {
			t.Errorf("job-name %d bytes, valid UTF-8 %v", len(n), utf8.ValidString(n))
		}
		for _, ch := range n {
			if ch < 0x20 || ch >= 0x7f && ch < 0xa0 {
				t.Fatalf("job-name has control character %U: %+q", ch, n[:40])
			}
		}
	}
	if !seen {
		t.Fatal("no Print-Job request")
	}
}

type failRoundTripper struct{ t *testing.T }

func (f failRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	f.t.Errorf("unexpected HTTP request to %s", r.URL)
	return nil, errors.New("unexpected request")
}

// FILE-02 / PS-7: plain HTTP CUPS refuses remote (non-loopback) servers,
// whether configured via $CUPS_SERVER or Config.Server.
func TestSec3RemoteCUPSServerRefused(t *testing.T) {
	remotes := []string{
		"cups.example.com",
		"cups.example.com:631",
		"192.168.1.50:631",
		"10.0.0.5",
		"[2001:db8::1]:631",
		"169.254.169.254:631",
	}
	for _, srv := range remotes {
		c := NewClientConfig(Config{Server: srv, HTTPClient: &http.Client{Transport: failRoundTripper{t}}})
		if _, err := c.Printers(context.Background()); !errors.Is(err, ErrInsecureServer) {
			t.Errorf("Config.Server=%q: got err %v, want ErrInsecureServer", srv, err)
		}
		t.Setenv("CUPS_SERVER", srv)
		cEnv := NewClientConfig(Config{HTTPClient: &http.Client{Transport: failRoundTripper{t}}})
		if _, err := cEnv.Printers(context.Background()); !errors.Is(err, ErrInsecureServer) {
			t.Errorf("CUPS_SERVER=%q: got err %v, want ErrInsecureServer", srv, err)
		}
	}
	// Loopback control check refuses non-loopback targets (e.g. poisoned /etc/hosts).
	for _, addr := range []string{"192.168.1.50:631", "8.8.8.8:631", "[2001:db8::1]:631"} {
		if err := loopbackOnlyControl("tcp4", addr, nil); !errors.Is(err, ErrInsecureServer) {
			t.Errorf("loopbackOnlyControl(%q) = %v, want ErrInsecureServer", addr, err)
		}
	}
	for _, addr := range []string{"127.0.0.1:631", "[::1]:631"} {
		if err := loopbackOnlyControl("tcp", addr, nil); err != nil {
			t.Errorf("loopbackOnlyControl(%q) = %v, want nil", addr, err)
		}
	}
	// Loopback hosts remain allowed.
	for _, local := range []string{"localhost", "localhost:631", "127.0.0.1:631", "[::1]:631"} {
		if !isLocalCUPSHost(local) {
			t.Errorf("isLocalCUPSHost(%q) = false, want true", local)
		}
	}
}
