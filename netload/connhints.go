package netload

import (
	"crypto/tls"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync"
)

// Multiplexing hints for request schedulers.
//
// A scheduler that caps requests per host (six, as for HTTP/1.1 in
// Chrome) wastes round trips on HTTP/2 servers, which take many
// concurrent streams on one connection. The loader records the origins
// it has negotiated h2 with (ALPN at connection time, or the protocol
// of a response) so schedulers can lift the cap for them.

const maxMuxHosts = 4096

type muxHosts struct {
	mu sync.Mutex
	m  map[string]struct{}
}

func muxKey(partition, scheme, host string) string {
	return partition + "\x00" + strings.ToLower(scheme) + "://" + strings.ToLower(host)
}

func (h *muxHosts) add(partition, scheme, host string) {
	if partition == "" {
		return // opaque top-level contexts keep no shared hints
	}
	key := muxKey(partition, scheme, host)
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.m[key]; ok {
		return
	}
	if h.m == nil || len(h.m) >= maxMuxHosts {
		h.m = make(map[string]struct{}) // a hint: forgetting is harmless
	}
	h.m[key] = struct{}{}
}

func (h *muxHosts) has(partition, scheme, host string) bool {
	if partition == "" {
		return false
	}
	key := muxKey(partition, scheme, host)
	h.mu.Lock()
	defer h.mu.Unlock()
	_, ok := h.m[key]
	return ok
}

func (h *muxHosts) clear() {
	h.mu.Lock()
	h.m = nil
	h.mu.Unlock()
}

// Multiplexed reports whether requests to u's origin (scheme and host,
// with port) have been seen going over HTTP/2 in u's own first-party
// network partition: a scheduler may then run many of them at once.
func (l *Loader) Multiplexed(u *url.URL) bool {
	if u == nil {
		return false
	}
	return l.MultiplexedIn(partitionSite(u), u)
}

// MultiplexedIn reports whether requests to u's origin have been seen
// going over HTTP/2 within the given network partition (NetworkPartition).
// Hints are partitioned so HTTP/2 capability cannot act as a cross-site
// tracking channel.
func (l *Loader) MultiplexedIn(partition string, u *url.URL) bool {
	if u == nil || partition == "" {
		return false
	}
	return l.mux.has(partition, u.Scheme, u.Host)
}

// muxTrace wraps t so a connection that negotiated h2 marks u's origin
// as multiplexed in partition as soon as the request gets it.
func (l *Loader) muxTrace(t *httptrace.ClientTrace, partition string, u *url.URL) *httptrace.ClientTrace {
	if partition == "" {
		return t
	}
	scheme, host := u.Scheme, u.Host
	got := t.GotConn
	t.GotConn = func(ci httptrace.GotConnInfo) {
		if got != nil {
			got(ci)
		}
		if tc, ok := ci.Conn.(interface{ ConnectionState() tls.ConnectionState }); ok && tc.ConnectionState().NegotiatedProtocol == "h2" {
			l.mux.add(partition, scheme, host)
		}
	}
	return t
}
