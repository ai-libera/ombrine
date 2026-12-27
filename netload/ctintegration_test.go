package netload

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/asn1"
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

func TestCTHandshakePolicy(t *testing.T) {
	ca := newOCSPTestCA(t, "test root")
	leaf, _ := ca.issue(t, 2, false, nil, "www.example.org")
	cs := tls.ConnectionState{ServerName: "www.example.org", VerifiedChains: [][]*x509.Certificate{{leaf, ca.cert}}}
	verify := NewTLSConfig().VerifyConnection
	if err := verify(cs); err != nil {
		t.Fatalf("default: %v", err)
	}
	root := sha256Of(ca.cert)
	p := &CTPolicy{published: time.Now().Add(-time.Hour), roots: map[[32]byte]bool{root: true}}
	cfg := ctConfig(p)
	verify = cfg.VerifyConnection
	for _, resume := range []bool{false, true} {
		cs.DidResume = resume
		if err := verify(cs); err == nil || !IsTLSError(err) {
			t.Errorf("missing SCTs, resumed=%v: got %v, want TLS error", resume, err)
		}
	}
	cs.DidResume = false
	cs.ServerName = "lab.localhost"
	if err := verify(cs); err != nil {
		t.Fatal(err)
	}
	cs.ServerName = "www.example.org"

	for _, ip := range []string{"127.0.0.1", "192.168.0.1", "fd00::1", "fe80::1", "::1"} {
		local := ctDirectConfig(cfg, &net.TCPAddr{IP: net.ParseIP(ip)})
		if err := local.VerifyConnection(cs); err != nil {
			t.Errorf("%s: %v", ip, err)
		}
	}
	if err := ctDirectConfig(cfg, &net.TCPAddr{IP: net.ParseIP("192.0.2.1")}).VerifyConnection(cs); err != errCT {
		t.Fatal(err)
	}
	now := time.Now()
	for _, q := range []CTPolicy{
		{published: now, roots: map[[32]byte]bool{}},
		{published: now.Add(-70 * 24 * time.Hour), roots: p.roots},
		{published: now, roots: p.roots, exempt: func(id [32]byte) bool { return id == root }},
	} {
		if err := q.verify(cs, asn1.RawValue{}, now); err != nil {
			t.Error(err)
		}
	}
	state := new(NetworkState)
	state.SetCT(p)
	cfg = NewTLSConfig()
	state.useAnchors(cfg, &trustAnchors{added: map[[32]byte]bool{root: true}})
	if err := cfg.VerifyConnection(cs); err != nil {
		t.Fatal(err)
	}
	cs.OCSPResponse = buildOCSP(t, leaf, ca.cert, ocspSpec{status: 1, signer: ca.cert, signerKey: ca.key})
	var revoked *CertRevokedError
	if err := cfg.VerifyConnection(cs); !errors.As(err, &revoked) {
		t.Fatalf("revocation lost: %v", err)
	}
}

func ctConfig(p *CTPolicy) *tls.Config {
	state := NewNetworkState(false)
	state.SetCT(p)
	cfg := NewTLSConfig()
	state.useAnchors(cfg, state.anchors())
	return cfg
}

func TestCTFreshnessBoundary(t *testing.T) {
	now := time.Now()
	p := CTPolicy{published: now}
	if !p.Fresh(now.Add(70*24*time.Hour-time.Nanosecond)) || p.Fresh(now.Add(70*24*time.Hour)) || p.Fresh(now.Add(-time.Nanosecond)) {
		t.Fatal("freshness boundary")
	}
	if len(ctPublicRoots) < 100 || len(ctPublicRoots) != len(strings.Fields(ctRootIDs)) {
		t.Fatal("missing, malformed or duplicate public anchors")
	}
}

func TestCTPolicyIsolation(t *testing.T) {
	ca := newOCSPTestCA(t, "test root")
	leaf, _ := ca.issue(t, 2, false, nil, "www.example.org")
	cs := tls.ConnectionState{ServerName: "www.example.org", VerifiedChains: [][]*x509.Certificate{{leaf, ca.cert}}}
	state := NewNetworkState(true)
	state.SetCT(&CTPolicy{published: time.Now(), roots: map[[32]byte]bool{sha256Of(ca.cert): true}})
	cfg := NewTLSConfig()
	state.useAnchors(cfg, state.anchors())
	if !IsCTError(cfg.VerifyConnection(cs)) || NewTLSConfig().VerifyConnection(cs) != nil {
		t.Fatal("policy isolation")
	}
	state.SetCT(nil)
	if cfg.VerifyConnection(cs) != nil {
		t.Fatal("disabled policy retained")
	}
}
