package profile

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"browser/netload"
)

type ctTransport func(*http.Request) (*http.Response, error)

func (f ctTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestCTDownload(t *testing.T) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	pub, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
	c := CTProvider{"https://example.test/list", "https://example.test/signature", string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pub})), false}
	var ops []any
	now := time.Now().UTC().Truncate(time.Second)
	for _, name := range []string{"east", "west"} {
		k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		der, _ := x509.MarshalPKIXPublicKey(&k.PublicKey)
		id := sha256.Sum256(der)
		ops = append(ops, map[string]any{"name": name, "logs": []any{map[string]any{"key": der, "log_id": id[:], "state": map[string]any{"qualified": map[string]any{"timestamp": now}}}}})
	}
	data, _ := json.Marshal(map[string]any{"operators": ops, "log_list_timestamp": now})
	digest := sha256.Sum256(data)
	proof, _ := ecdsa.SignASN1(rand.Reader, key, digest[:])
	var calls int
	status := 200
	l := &netload.Loader{Client: &http.Client{Transport: ctTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Header.Get("Cookie") != "" || r.Header.Get("Referer") != "" {
			t.Fatal("request leaked state")
		}
		body := data
		if r.URL.Path == "/signature" {
			body = proof
		}
		return &http.Response{StatusCode: status, Header: http.Header{"Location": {"https://other.test/"}}, Body: io.NopCloser(strings.NewReader(string(body))), Request: r}, nil
	})}}
	fetch := func(c CTProvider) (ctRecord, *netload.CTPolicy) { return fetchCT(context.Background(), l, c) }
	for _, bad := range []CTProvider{{List: "http://example.test"}, {List: c.List, Key: c.Key}, {List: c.List, Signature: c.Signature}, {List: "https://user@example.test/"}} {
		if _, p := fetch(bad); p != nil || calls != 0 {
			t.Fatal("invalid configuration sent")
		}
	}
	rec, policy := fetch(c)
	if policy == nil || calls != 2 || !policy.Published().Equal(now) {
		t.Fatal("signed download", calls)
	}
	dir := t.TempDir()
	open := func() *Profile {
		p, err := Open(Options{Dir: dir, CacheBytes: -1})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := open()
	if p.CTStatus().List != "" || !p.commitCT(rec, policy) {
		t.Fatal("initial state")
	}
	p.Close()
	p = open()
	if s := p.CTStatus(); s.CTProvider != c || s.Stale || s.Failed || !s.Published.Equal(now) || p.ct.timer != nil {
		t.Fatal("restore", s)
	}
	priv := OpenPrivate(DefaultPrefs(), nil)
	priv.LinkRegular(p)
	if priv.CTStatus().List != c.List {
		t.Fatal("missing private policy")
	}
	priv.Close()
	rec.Auto = true
	p.ct.mu.Lock()
	ok := p.commitCT(rec, policy)
	p.scheduleCT()
	armed := p.ct.timer != nil
	p.ct.mu.Unlock()
	if !ok || !armed || !p.DisableCT() || p.ct.timer != nil {
		t.Fatal("refresh lifecycle")
	}
	p.Close()
	proof[0] ^= 1
	if _, policy := fetch(c); policy != nil {
		t.Fatal("invalid signature")
	}
	rec.Proof = proof
	b, _ := json.Marshal(rec)
	if err := writeFileAtomic(dir+"/"+ctFile, b); err != nil {
		t.Fatal(err)
	}
	p = open()
	if !p.CTStatus().Failed || p.ct.policy != nil || !p.DisableCT() {
		t.Fatal("invalid stored signature")
	}
	p.Close()
	p = open()
	defer p.Close()
	if p.CTStatus().List != "" {
		t.Fatal("disable lost")
	}
	c.Signature, c.Key = "", ""
	if _, policy := fetch(c); policy == nil {
		t.Fatal("unsigned download")
	}
	status = 302
	before := calls
	if _, policy := fetch(c); policy != nil || calls != before+1 {
		t.Fatal("redirect followed")
	}
}
