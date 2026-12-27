package pc

import (
	"crypto/x509"
	"errors"
	"net/http/httptest"
	"net/netip"
	"testing"

	"browser/netload"
)

func TestRootFilterTURN(t *testing.T) {
	s := httptest.NewTLSServer(nil)
	defer s.Close()
	n := systemNet{roots: x509.NewCertPool()}
	n.roots.AddCert(s.Certificate())
	st := netload.NewNetworkState(false)
	defer netload.SetDefaultNetworkState(netload.DefaultNetworkState())
	netload.SetDefaultNetworkState(st)
	for _, off := range []bool{false, true, false} {
		st.SetRootFilter(off, nil)
		c, err := n.DialTLS(t.Context(), netip.MustParseAddrPort(s.Listener.Addr().String()), "example.com")
		if c != nil {
			c.Close()
		}
		if (err != nil) != off || errors.Is(err, netload.ErrRootDisabled) != off {
			t.Fatalf("off=%v: %v", off, err)
		}
	}
}
