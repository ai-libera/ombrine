package ice

import (
	"errors"
	"net/netip"
	"strings"
	"testing"

	"browser/rtc"
)

func TestLocalDevicesICE(t *testing.T) {
	policy := rtc.Policy{Block: func(host string, port uint16, kind string) bool {
		return strings.HasSuffix(host, ".local") || host == "10.0.0.1"
	}}
	a, err := NewAgent(Config{Net: &mnet{}, Policy: policy, Ufrag: "ufrag", Pwd: "abcdefghijklmnopqrstuvwxyz"})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	c := Candidate{Host: "12345678-1234-4123-8123-123456789abc.local", Addr: netip.AddrPortFrom(netip.Addr{}, 3478)}
	if err := a.AddRemoteCandidate(c); !errors.Is(err, rtc.ErrPolicy) {
		t.Errorf("expected policy refusal before mDNS lookup, got %v", err)
	}
	c.Addr = netip.MustParseAddrPort("[::ffff:10.0.0.1]:3478")
	if err := a.addRemote(a.cur, c); !errors.Is(err, rtc.ErrPolicy) {
		t.Errorf("resolved candidate: %v", err)
	}
	for _, scheme := range []string{"stun", "turn", "turns"} {
		u := serverURL{scheme: scheme, host: "ice.example", port: 3478}
		for _, ip := range []string{"203.0.113.1", "10.0.0.1", "::ffff:10.0.0.1"} {
			a.resolved[u.host] = []netip.Addr{netip.MustParseAddr(ip)}
			if ap, pending := a.serverAddr(u, netip.Addr{}); pending || ap.IsValid() != (ip == "203.0.113.1") {
				t.Errorf("%s resolved to %s: got %v, pending %v", scheme, ip, ap, pending)
			}
		}
	}
}

func TestLocalDevicesNoMDNS(t *testing.T) {
	e := newEnv(t, 33)
	h := twoIfaceHost(e)
	md := e.mdnsConn(h, &mbus{}, "10.9.0.2")
	defer md.Close()
	p := e.agent("p", h, true, func(c *Config) {
		c.Policy = rtc.Policy{MDNSHost: true, DisableMDNS: true}
		c.MDNS = md
	})
	defer p.a.Close()
	gatherOnly(e, p)
	if p.a.mdnsNames != 0 || len(p.cands) != 0 {
		t.Errorf("registered %d names, published %v", p.a.mdnsNames, p.cands)
	}
}
