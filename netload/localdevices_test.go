package netload

import (
	"context"
	"errors"
	"net/url"
	"testing"
)

func TestLocalDevicePolicy(t *testing.T) {
	l := NewLoader()
	defer l.CloseIdleConnections()
	l.AllowPrivateNetwork = true
	l.LookupIP = lookupTo(map[string]string{"printer.test": "127.0.0.1"})
	page := mustURL(t, "http://localhost/")
	l.SetLocalDevicePolicy(func(ini, top *url.URL) bool { return ini == page })
	ctx := context.Background()
	r := Request{Initiator: page, TopLevel: page, URL: mustURL(t, "http://printer.test/")}
	if _, err := l.Fetch(ctx, r); !errors.Is(err, ErrLocalNetworkAccess) {
		t.Errorf("resolved address: %v", err)
	}
	r.URL = mustURL(t, "http://127.0.0.1/")
	if err := l.Preconnect(ctx, r); !errors.Is(err, ErrLocalNetworkAccess) {
		t.Errorf("preconnect: %v", err)
	}
	if _, err := l.DialWebSocket(ctx, WebSocketRequest{URL: mustURL(t, "ws://127.0.0.1/"), Initiator: page}); !errors.Is(err, ErrLocalNetworkAccess) {
		t.Errorf("socket: %v", err)
	}
	for _, host := range []string{"10.0.0.1", "[fd00::1]", "[fe80::1]"} {
		r.URL = mustURL(t, "http://"+host+"/")
		if got := l.netClassFor(&r, r.URL, "GET", true); got != classPublic {
			t.Errorf("redirect to %s: class %v", host, got)
		}
	}
	l.AllowPrivateNetwork = false
	l.SetLocalDevicePolicy(func(*url.URL, *url.URL) bool { return false })
	r.Initiator = mustURL(t, "https://public.example/")
	if got := l.netClassFor(&r, r.URL, "GET", false); got != classPublic {
		t.Fatal("default weakened public-page policy")
	}
}

func TestLocalDeviceFrameResolution(t *testing.T) {
	l := NewLoader()
	defer l.CloseIdleConnections()
	l.AllowPrivateNetwork = true
	l.LookupIP = lookupTo(map[string]string{"printer.test": "::ffff:127.0.0.1"})
	top := mustURL(t, "http://localhost/")
	frame := mustURL(t, "http://127.0.0.1/")
	l.SetLocalDevicePolicy(func(ini, site *url.URL) bool { return site == top })
	ctx := context.Background()
	r := Request{Initiator: frame, TopLevel: top, URL: mustURL(t, "http://printer.test/")}
	// DNS hints can fill the cache. A later connection must still
	// check the address returned for this ordinary-looking name.
	if err := l.PrefetchDNS(ctx, r); err != nil {
		t.Fatal(err)
	}
	if err := l.Preconnect(ctx, r); !errors.Is(err, ErrLocalNetworkAccess) {
		t.Errorf("preconnect: %v", err)
	}
	ws := WebSocketRequest{URL: mustURL(t, "ws://printer.test/"), Initiator: frame, TopLevel: top}
	if _, err := l.DialWebSocket(ctx, ws); !errors.Is(err, ErrLocalNetworkAccess) {
		t.Errorf("WebSocket: %v", err)
	}
}
