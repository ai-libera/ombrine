package netload

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// helloSpyConn records the first TLS record (ClientHello) read by the server.
type helloSpyConn struct {
	net.Conn
	onHello func([]byte)
	buf     []byte
	done    bool
}

func (c *helloSpyConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if !c.done && n > 0 {
		c.buf = append(c.buf, p[:n]...)
		if len(c.buf) >= 5 && c.buf[0] == 22 { // TLS handshake record
			recLen := int(binary.BigEndian.Uint16(c.buf[3:5]))
			if len(c.buf) >= 5+recLen {
				c.done = true
				rec := append([]byte(nil), c.buf[5:5+recLen]...)
				if c.onHello != nil {
					c.onHello(rec)
				}
			}
		}
	}
	return n, err
}

type helloSpyListener struct {
	net.Listener
	conns  atomic.Int64
	mu     sync.Mutex
	hellos [][]byte
}

func (l *helloSpyListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	l.conns.Add(1)
	return &helloSpyConn{
		Conn: c,
		onHello: func(rec []byte) {
			l.mu.Lock()
			l.hellos = append(l.hellos, rec)
			l.mu.Unlock()
		},
	}, nil
}

// parseClientHelloExtensions extracts the TLS extension IDs from a ClientHello
// handshake message (handshake type 1).
func parseClientHelloExtensions(t *testing.T, rec []byte) map[uint16]bool {
	t.Helper()
	if len(rec) < 4 || rec[0] != 1 {
		t.Fatalf("expected ClientHello handshake (type 1), got len=%d type=%d", len(rec), rec[0])
	}
	msgLen := int(rec[1])<<16 | int(rec[2])<<8 | int(rec[3])
	if len(rec) < 4+msgLen {
		t.Fatalf("truncated ClientHello: have %d need %d", len(rec), 4+msgLen)
	}
	b := rec[4 : 4+msgLen]
	// legacy_version (2) + random (32)
	if len(b) < 35 {
		t.Fatalf("short ClientHello")
	}
	b = b[34:]
	sidLen := int(b[0])
	if len(b) < 1+sidLen+2 {
		t.Fatalf("short session id")
	}
	b = b[1+sidLen:]
	csLen := int(binary.BigEndian.Uint16(b[:2]))
	if len(b) < 2+csLen+1 {
		t.Fatalf("short cipher suites")
	}
	b = b[2+csLen:]
	compLen := int(b[0])
	if len(b) < 1+compLen {
		t.Fatalf("short compression methods")
	}
	b = b[1+compLen:]
	exts := map[uint16]bool{}
	if len(b) < 2 {
		return exts
	}
	extLen := int(binary.BigEndian.Uint16(b[:2]))
	b = b[2:]
	if len(b) < extLen {
		t.Fatalf("short extensions")
	}
	b = b[:extLen]
	for len(b) >= 4 {
		id := binary.BigEndian.Uint16(b[:2])
		l := int(binary.BigEndian.Uint16(b[2:4]))
		if len(b) < 4+l {
			t.Fatalf("truncated extension 0x%04x", id)
		}
		exts[id] = true
		b = b[4+l:]
	}
	return exts
}

func releaseTestCert(t *testing.T) (tls.Certificate, *x509.Certificate) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(-time.Hour)
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Ombrine Test CA"},
		NotBefore:             now,
		NotAfter:              now.Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leafTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "ombrine.org"},
		DNSNames:     []string{"ombrine.org"},
		NotBefore:    now,
		NotAfter:     now.Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTmpl, caCert, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{leafDER, caDER}, PrivateKey: leafKey}, caCert
}

// TestReleaseDataNoTLSResumptionOrPool exercises the production ReleaseData
// path (no Loader.Client override) with a persistent-style NetworkState(true)
// and verifies: no TLS session resumption, no ticket/PSK extensions in
// ClientHello, a fresh TCP connection per request, no shared connection pool,
// and no cookie leakage.
func TestReleaseDataNoTLSResumptionOrPool(t *testing.T) {
	leafCert, caCert := releaseTestCert(t)
	for _, tc := range []struct {
		name     string
		maxVer   uint16
		closeSrv bool
	}{
		{"tls13_server_closes", tls.VersionTLS13, true},
		{"tls12_server_closes", tls.VersionTLS12, true},
		{"tls13_server_keepalive", tls.VersionTLS13, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rawLn, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			spy := &helloSpyListener{Listener: rawLn}
			tlsCfg := &tls.Config{
				Certificates:           []tls.Certificate{leafCert},
				MinVersion:             tls.VersionTLS12,
				MaxVersion:             tc.maxVer,
				SessionTicketsDisabled: false,
				NextProtos:             []string{"http/1.1"},
			}
			var resumed atomic.Int64
			var reqs atomic.Int64
			srv := &http.Server{
				Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					reqs.Add(1)
					if r.TLS != nil && r.TLS.DidResume {
						resumed.Add(1)
					}
					if r.Header.Get("User-Agent") != "ReleaseCheck" {
						t.Errorf("User-Agent = %q", r.Header.Get("User-Agent"))
					}
					if r.Header.Get("Accept-Encoding") != "identity" {
						t.Errorf("Accept-Encoding = %q", r.Header.Get("Accept-Encoding"))
					}
					for _, bad := range []string{"Cookie", "Referer", "Accept-Language", "Sec-CH-UA"} {
						if v := r.Header.Get(bad); v != "" {
							t.Errorf("unexpected header %s=%q", bad, v)
						}
					}
					w.Header().Set("Set-Cookie", "track=1; Path=/")
					if tc.closeSrv {
						w.Header().Set("Connection", "close")
					}
					switch r.URL.Path {
					case "/release.json":
						_, _ = io.WriteString(w, `{"ok":1}`)
					case "/release.json.sig":
						_, _ = io.WriteString(w, `{"sig":1}`)
					default:
						http.NotFound(w, r)
					}
				}),
			}
			srv.SetKeepAlivesEnabled(!tc.closeSrv)
			tlsLn := tls.NewListener(spy, tlsCfg)
			go srv.Serve(tlsLn)
			defer srv.Close()

			SetDialOverride(func(ctx context.Context, network, addr string) (net.Conn, error) {
				if addr != "ombrine.org:443" {
					t.Errorf("unexpected dial target %q", addr)
				}
				return (&net.Dialer{}).DialContext(ctx, "tcp", rawLn.Addr().String())
			})
			defer SetDialOverride(nil)

			st := NewNetworkState(true) // persistent profile: resumption enabled
			st.SetExtraRoots([]*x509.Certificate{caCert})
			l := NewLoader()
			l.Net = st
			jar := NewCookieJar()
			l.Jar = jar
			u, _ := url.Parse("https://ombrine.org/")
			jar.SetCookies(u, []*http.Cookie{{Name: "session", Value: "secret", Path: "/"}})
			defer l.CloseIdleConnections()

			// Run two full checks (4 requests total).
			for check := 0; check < 2; check++ {
				got, err := l.ReleaseData(t.Context(), false)
				if err != nil || !bytes.Equal(got, []byte(`{"ok":1}`)) {
					t.Fatalf("check %d manifest: %q err=%v", check, got, err)
				}
				sig, err := l.ReleaseData(t.Context(), true)
				if err != nil || !bytes.Equal(sig, []byte(`{"sig":1}`)) {
					t.Fatalf("check %d sig: %q err=%v", check, sig, err)
				}
			}

			if got := reqs.Load(); got != 4 {
				t.Fatalf("requests = %d, want 4", got)
			}
			if got := resumed.Load(); got != 0 {
				t.Errorf("TLS sessions resumed = %d, want 0", got)
			}
			if got := spy.conns.Load(); got != 4 {
				t.Errorf("TCP connections = %d, want 4 (fresh connection per request)", got)
			}
			l.pools.mu.Lock()
			poolCount := len(l.pools.m)
			l.pools.mu.Unlock()
			if poolCount != 0 {
				t.Errorf("shared pools created = %d, want 0", poolCount)
			}
			spy.mu.Lock()
			hellos := append([][]byte(nil), spy.hellos...)
			spy.mu.Unlock()
			if len(hellos) != 4 {
				t.Fatalf("captured %d ClientHellos, want 4", len(hellos))
			}
			for i, rec := range hellos {
				exts := parseClientHelloExtensions(t, rec)
				for _, forbidden := range []struct {
					id   uint16
					name string
				}{
					{0x0023, "session_ticket"},
					{0x0029, "pre_shared_key"},
					{0x002d, "psk_key_exchange_modes"},
				} {
					if exts[forbidden.id] {
						t.Errorf("ClientHello #%d advertised forbidden extension %s (0x%04x)", i, forbidden.name, forbidden.id)
					}
				}
			}
			for _, ck := range jar.Cookies(u) {
				if ck.Name == "track" {
					t.Errorf("Set-Cookie from release response leaked into jar: %+v", ck)
				}
			}
		})
	}
}
