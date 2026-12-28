package netload

import (
	"context"
	"io"
	"net/url"
	"strings"
	"testing"
)

type remoteProbe struct {
	id      uint64
	streams int
}

func (p *remoteProbe) Fetch(ctx context.Context, r *Request) (*Response, error) {
	p.id = ClientFrom(ctx)
	return &Response{Client: 9}, nil
}
func (p *remoteProbe) FetchStream(ctx context.Context, r *Request) (*Response, *Stream, error) {
	p.streams++
	v, e := p.Fetch(ctx, r)
	return v, NewRemoteStream(io.NopCloser(strings.NewReader("abcd")), 3, nil), e
}
func TestRemote(t *testing.T) {
	p := &remoteProbe{}
	l := &Loader{Remote: p}
	ctx := WithClient(context.Background(), 7)
	for _, raw := range []string{"http://192.0.2.1", "https://192.0.2.1", "file:///private"} {
		u, _ := url.Parse(raw)
		r, e := l.Fetch(ctx, Request{URL: u})
		if e != nil || r.Client != 9 || p.id != 7 {
			t.Fatal(r, e)
		}
	}
	u, _ := url.Parse("https://192.0.2.1")
	_, s, e := l.FetchStream(ctx, Request{URL: u})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if _, e = s.ReadAll(); e == nil {
		t.Fatal("limit ignored")
	}
	if e = l.Preconnect(ctx, Request{}); e != ErrRemoteUnsupported {
		t.Fatal(e)
	}
	if e = l.PrefetchDNS(ctx, Request{}); e != ErrRemoteUnsupported {
		t.Fatal(e)
	}
	if _, e = l.DialWebSocket(ctx, WebSocketRequest{}); e != ErrRemoteUnsupported {
		t.Fatal(e)
	}
}
