package netload

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net/http"

	"browser/internal/brand"
)

const releaseURL = brand.ReleaseManifestURL
const ReleaseLimit = 64 << 10

// releaseTransport builds an unpooled, single-use transport for update checks:
// it applies the profile's DoH resolver, proxy, added roots and public-address
// guard, while disabling keep-alives and all TLS resumption state (no session
// tickets, no PSK modes, no ClientSessionCache, no shared pool).
func (l *Loader) releaseTransport(class netClass) *http.Transport {
	g := newGuardDialer(class, nil, l.LookupIP)
	g.state = l.Net
	g.key = poolKey{part: "", class: class, anon: true, h2: h2ProfilePlain, ua: "ReleaseCheck"}
	g.limits = &l.pools.limits
	pgen := l.pools.gen.Load()
	var sgen uint64
	if l.Net != nil {
		sgen = l.Net.connGen.Load()
	}
	g.stale = func() bool {
		return l.pools.gen.Load() != pgen || l.Net != nil && l.Net.connGen.Load() != sgen
	}
	tr := newClassTransport(g)
	if ta := l.Net.anchors(); ta != nil {
		l.Net.useAnchors(tr.TLSClientConfig, ta)
	}
	prevVerify := tr.TLSClientConfig.VerifyConnection
	tr.TLSClientConfig.VerifyConnection = func(cs tls.ConnectionState) error {
		if g.stale != nil && g.stale() {
			return ErrNetworkChanged
		}
		if prevVerify != nil {
			return prevVerify(cs)
		}
		return nil
	}
	tr.TLSClientConfig.SessionTicketsDisabled = true
	tr.TLSClientConfig.ClientSessionCache = nil
	tr.DisableKeepAlives = true
	tr.MaxConnsPerHost = 1
	return tr
}

// ReleaseData fetches the fixed release metadata or its detached signature on
// a fresh, unpooled connection with no TLS resumption state, bypassing page
// identity, cache, cookies, auth and response side effects.
func (l *Loader) ReleaseData(ctx context.Context, signature bool) ([]byte, error) {
	l.init()
	ctx, _ = withDialInfo(ctx)
	u := releaseURL
	if signature {
		u += ".sig"
	}
	r, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, err
	}
	r.Header.Set("User-Agent", "ReleaseCheck")
	r.Header.Set("Accept-Encoding", "identity")
	var resp *http.Response
	if l.client != nil {
		resp, err = l.client.Do(r)
	} else {
		noRedirect := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		for n := 0; ; n++ {
			tr := l.releaseTransport(classPublic)
			client := &http.Client{Transport: tr, CheckRedirect: noRedirect}
			req := r
			if n > 0 {
				req = r.Clone(ctx)
			}
			resp, err = client.Do(req)
			if err != nil {
				tr.CloseIdleConnections()
				if n < 2 && errors.Is(err, ErrNetworkChanged) && ctx.Err() == nil {
					continue
				}
				return nil, err
			}
			defer tr.CloseIdleConnections()
			break
		}
	}
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.ContentLength > ReleaseLimit {
		return nil, errors.New("release response rejected")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, ReleaseLimit+1))
	if len(data) > ReleaseLimit {
		return nil, errors.New("release too large")
	}
	return data, err
}
