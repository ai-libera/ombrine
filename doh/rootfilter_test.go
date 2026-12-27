package doh

import (
	"testing"

	"browser/netload"
)

func TestRootFilterDoH(t *testing.T) {
	d := newTestDoH(t)
	d.add("www.example.test", TypeA, 300, []byte{192, 0, 2, 10})
	st := netload.NewNetworkState(false)
	for _, off := range []bool{false, true, false} {
		var ids []string
		if off {
			ids = []string{netload.RootID(d.srv.Certificate())}
		}
		st.SetRootFilter(false, ids)
		r, err := New(Config{Network: st, Mode: ModeStrict, Server: d.server(t, false), RootCAs: d.roots(), NoSearchDomains: true})
		if err != nil {
			t.Fatal(err)
		}
		_, err = r.Resolve(t.Context(), "www.example.test")
		r.Close()
		if (err != nil) != off {
			t.Fatalf("off=%v: %v", off, err)
		}
	}
}
