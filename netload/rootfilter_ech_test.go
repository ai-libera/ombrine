package netload

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
)

func TestRootFilterECHRejection(t *testing.T) {
	for _, tt := range []struct {
		name                               string
		retry, allOff, disabled, wrongName bool
	}{
		{name: "disabled", disabled: true},
		{name: "disabledRetryConfig", retry: true, disabled: true},
		{name: "allOff", allOff: true},
		{name: "wrongPublicName", wrongName: true},
		{name: "enabled"},
		{name: "enabledRetryConfig", retry: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			public := "public.test"
			if tt.wrongName {
				public = "other.test"
			}
			_, list := echTestKey(t, 1, public, false)
			var keys []tls.EncryptedClientHelloKey
			if tt.retry {
				key, _ := echTestKey(t, 2, public, true)
				keys = []tls.EncryptedClientHelloKey{key}
			}
			srv, pool, _ := echServer(t, keys)
			port := srvPort(t, srv)
			fr := &fakeResolver{res: Resolution{Addrs: []netip.Addr{netip.MustParseAddr("127.0.0.1")}, ECHConfigList: list}}
			g := echDialer(t, fr, pool, port)
			id := RootID(srv.Certificate())
			if tt.allOff {
				g.state.SetRootFilter(true, nil)
			} else {
				g.state.SetRootFilter(!tt.disabled, []string{id})
			}
			cfg := g.state.NewTLSConfig()
			cfg.RootCAs = pool
			g.tr.TLSClientConfig = cfg

			// Even a failed second handshake could already have sent the site name.
			var dials atomic.Int32
			g.dialIP = func(ctx context.Context, network, addr string) (net.Conn, error) {
				dials.Add(1)
				return g.d.DialContext(ctx, network, addr)
			}
			c, err := g.dialTLS(t.Context(), "tcp", "site.test:"+port)
			if c != nil {
				defer c.Close()
			}
			want := int32(1)
			switch {
			case tt.wrongName:
				var he x509.HostnameError
				if !errors.As(err, &he) {
					t.Fatalf("expected public name error, got %v", err)
				}
			case tt.disabled || tt.allOff:
				if !errors.Is(err, ErrRootDisabled) {
					t.Fatalf("expected disabled root, got %v", err)
				}
			default:
				want = 2
				if err != nil {
					t.Fatal(err)
				}
				if c.(*tls.Conn).ConnectionState().ECHAccepted != tt.retry {
					t.Fatal("unexpected retry mode")
				}
			}
			if n := dials.Load(); n != want {
				t.Fatalf("made %d connections, want %d", n, want)
			}
		})
	}
}
