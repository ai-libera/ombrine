package engine

import (
	"context"
	"net/url"
	"testing"
	"time"

	"browser/netload"
)

type clientRemote struct{ seen []uint64 }

func (r *clientRemote) Fetch(ctx context.Context, q *netload.Request) (*netload.Response, error) {
	r.seen = append(r.seen, netload.ClientFrom(ctx))
	return &netload.Response{URL: q.URL}, nil
}
func (r *clientRemote) FetchStream(ctx context.Context, q *netload.Request) (*netload.Response, *netload.Stream, error) {
	v, e := r.Fetch(ctx, q)
	return v, nil, e
}
func TestDocumentClientContext(t *testing.T) {
	p := newWebPage(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r := &clientRemote{}
	l := &netload.Loader{Remote: r}
	if !p.Do(ctx, func(*Doc) {
		u, _ := url.Parse("https://192.0.2.1/")
		parent := p.newDoc(u)
		defer parent.destroy()
		parent.loadResponse(&netload.Response{URL: u, Client: 11, ContentType: "text/html", Body: []byte("<p>test</p>")})
		frame := p.newDocIn(u, parent, nil, sandboxFlags{}, parent, false)
		defer frame.destroy()
		frame.loadResponse(&netload.Response{URL: u, Client: 12, ContentType: "text/html", Body: []byte("<p>frame</p>")})
		blankURL, _ := url.Parse("about:blank")
		blank := p.newDocIn(blankURL, parent, nil, sandboxFlags{}, parent, false)
		defer blank.destroy()
		dataURL, _ := url.Parse("data:text/html,test")
		opaque := p.newDocIn(dataURL, parent, nil, sandboxFlags{}, parent, false)
		defer opaque.destroy()
		sandboxed := p.newDocIn(u, parent, nil, sandboxFlags{on: true}, parent, false)
		defer sandboxed.destroy()
		sandboxed.responseClient(&netload.Response{Client: 99})
		for _, ds := range []*docState{parent, frame, blank, opaque, sandboxed} {
			l.Fetch(ds.ctx, netload.Request{URL: u})
		}
	}) {
		t.Fatal("timeout")
	}
	want := []uint64{11, 12, 11, 0, 0}
	if len(r.seen) != len(want) {
		t.Fatal(r.seen)
	}
	for i, v := range want {
		if r.seen[i] != v {
			t.Fatal(r.seen)
		}
	}
}
