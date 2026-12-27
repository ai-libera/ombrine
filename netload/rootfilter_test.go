package netload

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestRootFilterClients(t *testing.T) {
	_, a, port := trustServer(t)
	_, b, other := trustServer(t)
	s := NewNetworkState(true)
	s.SetExtraRoots([]*x509.Certificate{a, b})
	l := trustLoader(s)
	defer l.CloseIdleConnections()
	for _, off := range []bool{false, true, false} {
		var ids []string
		if off {
			ids = []string{RootID(a)}
		}
		s.SetRootFilter(false, ids)
		for _, p := range []string{port, other} {
			u, _ := url.Parse("https://site.test:" + p + "/")
			blocked := off && p == port
			for _, req := range []Request{{Dest: DestDocument}, {Dest: DestImage}, {Dest: DestEmpty}, {Download: true}} {
				req.URL = u
				req.InitiatorAddressSpace = AddressLoopback
				_, err := l.Fetch(t.Context(), req)
				if (err != nil) != blocked || errors.Is(err, ErrRootDisabled) != blocked {
					t.Fatalf("blocked=%v dest=%v: %v", blocked, req.Dest, err)
				}
			}
		}
	}
	s.SetRootFilter(true, []string{RootID(b)})
	if err := s.CheckRoots(tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{a}, {b}}}); err != nil {
		t.Fatal(err)
	}
}

func TestRootCatalog(t *testing.T) {
	_, a, _ := trustServer(t)
	_, b, _ := trustServer(t)
	dir := t.TempDir()
	bundle := filepath.Join(dir, "bundle")
	enc := func(c *x509.Certificate) []byte {
		return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw})
	}
	if err := os.WriteFile(bundle, append(enc(a), enc(b)...), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSL_CERT_FILE", bundle)
	t.Setenv("SSL_CERT_DIR", dir)
	var c rootCatalog
	c.unix()
	c.add(a.Raw)
	c.add([]byte("broken"))
	if len(c.certs) != 2 {
		t.Fatal(len(c.certs))
	}
	var mobile rootCatalog
	mobile.dir(dir)
	if len(mobile.certs) != 2 {
		t.Fatal("directory")
	}
}

func TestRootFilterWebSocket(t *testing.T) {
	srv := wsTestServer(t, true)
	l := NewLoader()
	l.Net = NewNetworkState(false)
	l.Net.SetExtraRoots([]*x509.Certificate{srv.Certificate()})
	defer l.CloseIdleConnections()
	for _, off := range []bool{false, true, false} {
		var ids []string
		if off {
			ids = []string{RootID(srv.Certificate())}
		}
		l.Net.SetRootFilter(false, ids)
		wc, err := l.DialWebSocket(t.Context(), WebSocketRequest{URL: wsURL(srv, "/ok"), Initiator: mustURL(t, srv.URL), Origin: srv.URL})
		if wc != nil {
			wc.Conn.Close()
		}
		if (err != nil) != off || errors.Is(err, ErrRootDisabled) != off {
			t.Fatalf("off=%v: %v", off, err)
		}
	}
}

func TestRootFilterStreamDownload(t *testing.T) {
	_, ca, port := trustServer(t)
	s := NewNetworkState(true)
	s.SetExtraRoots([]*x509.Certificate{ca})
	l := trustLoader(s)
	defer l.CloseIdleConnections()
	req := Request{URL: mustURL(t, "https://site.test:"+port+"/file"), Dest: DestDocument,
		Download: true, InitiatorAddressSpace: AddressLoopback}
	for _, off := range []bool{false, true, false} {
		var ids []string
		if off {
			ids = []string{RootID(ca)}
		}
		s.SetRootFilter(false, ids)
		resp, stream, err := l.FetchStream(t.Context(), req)
		if stream != nil {
			stream.Close()
		}
		if off {
			if !errors.Is(err, ErrRootDisabled) || resp != nil || stream != nil {
				t.Fatalf("disabled download returned response=%v stream=%v err=%v", resp != nil, stream != nil, err)
			}
		} else if err != nil || resp == nil {
			t.Fatalf("enabled download: %v", err)
		}
	}
}
