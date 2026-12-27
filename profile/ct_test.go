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

func TestCTAssetDownload(t *testing.T) {
	stamp := time.Now().UTC().Add(-90 * 24 * time.Hour)
	var ops []any
	for i, name := range []string{"east", "west"} {
		k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		der, _ := x509.MarshalPKIXPublicKey(&k.PublicKey)
		id := sha256.Sum256(der)
		log := map[string]any{"description": name, "mmd": 86400, "key": der, "log_id": id[:], "state": map[string]any{"usable": map[string]any{"timestamp": stamp, "version": "1"}}}
		op := map[string]any{"name": name, "email": []string{}, "logs": []any{}, "tiled_logs": []any{}}
		if i == 0 {
			log["url"] = "https://log.example.test/"
			op["logs"] = []any{log}
		} else {
			log["submission_url"] = "https://submit.example.test/"
			log["monitoring_url"] = "https://tiles.example.test/"
			log["tls_only"] = false
			op["tiled_logs"] = []any{log}
		}
		ops = append(ops, op)
	}
	doc := map[string]any{"$schema": "https://example.test/log_list_schema_v5.json", "version": "525", "assetVersion": 42, "assetVersionV2": 43, "operators": ops}
	data, _ := json.Marshal(doc)
	status := 200
	l := &netload.Loader{Client: &http.Client{Transport: ctTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(string(data))), Request: r}, nil
	})}}
	fetch := func() (ctRecord, *netload.CTPolicy) {
		return fetchCT(context.Background(), l, CTProvider{List: "https://example.test/list"})
	}
	rec, policy := fetch()
	if policy == nil || !policy.Fresh(rec.Updated) {
		t.Fatal("timestamp-free list rejected")
	}

	dir := t.TempDir()
	open := func() *Profile {
		p, err := Open(Options{Dir: dir, CacheBytes: -1})
		if err != nil {
			t.Fatal(err)
		}
		p.CTStatus()
		return p
	}
	rec.Updated = time.Now().UTC().Add(-71 * 24 * time.Hour)
	old, err := netload.ParseCTAt(data, nil, "", nil, rec.Updated)
	p := open()
	if err != nil || !p.commitCT(rec, old) {
		t.Fatal("save", err)
	}
	p.Close()
	p = open()
	if s := p.CTStatus(); !s.Stale || !s.Published.IsZero() || !s.Checked.Equal(rec.Updated) {
		t.Fatal("restart changed age", s)
	}
	status = 503
	if _, failed := fetch(); failed != nil || !p.CTStatus().Stale {
		t.Fatal("failed download renewed list")
	}
	status = 200
	fresh, next := fetch()
	if next == nil || !next.CanReplace(p.ct.policy, true) || !p.commitCT(fresh, next) || p.CTStatus().Stale {
		t.Fatal("successful identical check did not renew list")
	}
	p.Close()
	p = open()
	defer p.Close()
	if s := p.CTStatus(); s.Stale || !s.Checked.Equal(fresh.Updated) {
		t.Fatal("lost verified check", s)
	}
	expiry := fresh.Updated.Add(70 * 24 * time.Hour)
	if p.ClaimCTWarning(expiry.Add(-time.Nanosecond)) || !p.ClaimCTWarning(expiry) || p.ClaimCTWarning(expiry.Add(time.Hour)) {
		t.Fatal("session warning boundary")
	}
	for _, tc := range []struct {
		version string
		asset   int
		accept  bool
	}{{"524", 43, false}, {"526", 41, false}, {"526", 43, true}, {"bad", 42, false}} {
		doc["version"], doc["assetVersion"] = tc.version, tc.asset
		data, _ = json.Marshal(doc)
		_, candidate := fetch()
		if (candidate != nil && candidate.CanReplace(next, false)) != tc.accept {
			t.Errorf("revision %+v", tc)
		}
	}
	doc["version"] = "526"
	doc["log_list_timestamp"] = nil
	data, _ = json.Marshal(doc)
	if _, candidate := fetch(); candidate != nil {
		t.Error("null publication used download time")
	}
}
