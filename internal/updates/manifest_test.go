package updates

import (
	"context"
	"crypto"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"browser/netload"
)

func sample() Manifest {
	exp := time.Now().UTC().AddDate(0, 0, 20).Format(time.DateOnly)
	return Manifest{
		Schema:   1,
		Issued:   5,
		Latest:   "1.10.0",
		Date:     "2026-01-01",
		Minimum:  "1.0.0",
		Download: Download,
		Expires:  exp,
		Releases: []Release{
			{"1.10.0", []Advisory{}},
			{"1.9.0", []Advisory{{"OM-1", "high", "1.2.0", "Fix"}}},
		},
		Files: []File{{"test.zip", 3, fmt.Sprintf("%x", sha256.Sum256([]byte("abc")))}},
	}
}

func TestCompare(t *testing.T) {
	m := sample()
	for v, w := range map[string]Status{"": Unknown, "0.9.1": Security, "1.1.0": Newer, "1.8.9": Security, "1.9.0": Newer, "1.10.0": Current, "2.0.0": Current} {
		if got, _ := m.Compare(v); got != w {
			t.Error(v, got)
		}
	}
}

func TestFile(t *testing.T) {
	m := sample()
	path := filepath.Join(t.TempDir(), "renamed")
	for _, s := range []string{"abc", "bad"} {
		if err := os.WriteFile(path, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
		name, err := m.Match(t.Context(), path)
		if err != nil || (name == "test.zip") != (s == "abc") {
			t.Fatal(name, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := m.Match(ctx, path); err != context.Canceled {
		t.Fatal(err)
	}
}

func TestSignedCheck(t *testing.T) {
	sk, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pq, err := mldsa.GenerateKey(mldsa.MLDSA87())
	if err != nil {
		t.Fatal(err)
	}
	k := keys{rsa: &sk.PublicKey}
	m := sample()
	encode := func(v any) []byte {
		b, e := json.Marshal(v)
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	good := encode(m)
	goodDigest := Digest(good)
	otherDigest := strings.Repeat("b", 64)
	m.Expires = "2026-01-02"
	expired := encode(m)
	m = sample()
	m.Expires = time.Now().UTC().AddDate(0, 0, 90).Format(time.DateOnly)
	tooFar := encode(m)
	for _, tc := range []struct {
		name       string
		data       []byte
		last       uint64
		lastDigest string
		ok         bool
	}{
		{"valid", good, 5, goodDigest, true},
		{"equivocation", good, 5, otherDigest, false},
		{"corrupt_digest", good, 5, "not-a-hex-digest", false},
		{"expired", expired, 0, "", false},
		{"too_far_expiry", tooFar, 0, "", false},
		{"rollback", good, 6, goodDigest, false},
		{"bad", good, 0, "", false},
		{"shortsalt", good, 0, "", false},
		{"unsigned", good, 0, "", false},
		{"wrongdomain", good, 0, "", false},
		{"oversize", make([]byte, 65537), 0, "", false},
		{"oversig", good, 0, "", false},
		{"malformed", []byte("{"), 0, "", false},
		{"deep", []byte(strings.Repeat("[", 20000)), 0, "", false},
		{"duplicate", []byte(`{"schema":1,` + string(good[1:])), 0, "", false},
		{"offline", good, 0, "", false},
		{"redirect", good, 0, "", false},
		{"hybrid", good, 0, "", true},
		{"missing", good, 0, "", false},
		{"badpq", good, 0, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key := k
			msg := append([]byte(Domain), tc.data...)
			if tc.name == "wrongdomain" {
				msg = tc.data
			}
			h := sha512.Sum384(msg)
			salt := 48
			if tc.name == "shortsalt" {
				salt = 20
			}
			s, err := rsa.SignPSS(rand.Reader, sk, crypto.SHA384, h[:], &rsa.PSSOptions{SaltLength: salt})
			if err != nil {
				t.Fatal(err)
			}
			if tc.name == "bad" {
				s[0] ^= 1
			}
			e := Envelope{[]Signature{{RSA, s}}}
			if tc.name == "unsigned" {
				e.Signatures = nil
			}
			if tc.name == "hybrid" || tc.name == "missing" || tc.name == "badpq" {
				key.ml = pq.PublicKey()
				sig, err := pq.Sign(rand.Reader, msg, nil)
				if err != nil {
					t.Fatal(err)
				}
				if tc.name == "badpq" {
					sig[0] ^= 1
				}
				if tc.name != "missing" {
					e.Signatures = append(e.Signatures, Signature{ML, sig})
				}
			}
			envelope := encode(e)
			if tc.name == "oversig" {
				envelope = make([]byte, 65537)
			}
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.UserAgent() != "ReleaseCheck" || len(r.Header) != 2 || r.Header.Get("Accept-Encoding") != "identity" {
					t.Errorf("headers %v", r.Header)
				}
				if tc.name == "redirect" {
					http.Redirect(w, r, "/other", 302)
					return
				}
				w.Header().Set("Set-Cookie", "id=secret")
				switch r.RequestURI {
				case "/release.json":
					w.Write(tc.data)
				case "/release.json.sig":
					w.Write(envelope)
				default:
					t.Error(r.RequestURI)
				}
			}))
			defer server.Close()
			client := server.Client()
			client.Timeout = 5 * time.Second
			client.Transport = localTransport{server.URL, client.Transport}
			if tc.name == "offline" {
				server.Close()
			}
			l := &netload.Loader{Client: client, UserAgent: "private"}
			got, err := fetch(t.Context(), l, tc.last, tc.lastDigest, key.verify)
			if (err == nil) != tc.ok {
				t.Fatal(err)
			}
			if tc.ok && got.Digest != Digest(tc.data) {
				t.Fatalf("digest mismatch: got %q want %q", got.Digest, Digest(tc.data))
			}
		})
	}
}

type localTransport struct {
	url string
	tr  http.RoundTripper
}

func (l localTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host != "ombrine.org" || r.URL.Scheme != "https" {
		return nil, invalid
	}
	q := r.Clone(r.Context())
	q.URL.Host = strings.TrimPrefix(l.url, "https://")
	return l.tr.RoundTrip(q)
}

func TestOverlongExpiryAndBidiRejected(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	m := sample()
	// 90-day expiry must be rejected (exceeds maximum metadata validity window).
	m.Expires = now.AddDate(0, 0, 90).Format(time.DateOnly)
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Parse(b, 0, "", now); err == nil {
		t.Error("Parse accepted 90-day expiry")
	}
	// Far-future expiry must be rejected.
	m.Expires = "2099-01-01"
	b, _ = json.Marshal(m)
	if _, err := Parse(b, 0, "", now); err == nil {
		t.Error("Parse accepted 2099-01-01 expiry")
	}
	// 30-day expiry succeeds and records digest; same-counter equivocation fails.
	m.Expires = now.AddDate(0, 0, DefaultValidityDays).Format(time.DateOnly)
	b, _ = json.Marshal(m)
	parsed, err := Parse(b, 0, "", now)
	if err != nil || parsed.Digest != Digest(b) {
		t.Fatalf("valid 30-day manifest rejected: err=%v", err)
	}
	if _, err := Parse(b, m.Issued, parsed.Digest, now); err != nil {
		t.Fatalf("identical repeat manifest rejected: %v", err)
	}
	m2 := m
	m2.Minimum = "1.1.0"
	b2, _ := json.Marshal(m2)
	if _, err := Parse(b2, m.Issued, parsed.Digest, now); err == nil {
		t.Error("Parse accepted different manifest with same issued counter")
	}
	// Bidi override / control characters in advisory prose must be rejected.
	for _, bad := range []string{"Fix \u202espoof", "Fix \u2066iso", "Fix \x00nul", "Fix \x1besc"} {
		m.Releases[1].Advisories[0].Text = bad
		b, _ = json.Marshal(m)
		if _, err := Parse(b, 0, "", now); err == nil {
			t.Errorf("Parse accepted hostile advisory text %q", bad)
		}
	}
}
