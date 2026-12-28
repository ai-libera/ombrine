package broker

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"browser/netload"
)

func TestAuthority(t *testing.T) {
	d := NewDocs()
	u, _ := url.Parse("https://192.0.2.1/a")
	id, _ := d.add(Doc{URL: u, Origin: "https://192.0.2.1"})
	n := NewNet(d, nil)
	base := NetRequest{Client: id, URL: u.String(), Mode: "cors", Credentials: "include"}
	for _, tc := range []struct {
		name string
		edit func(*NetRequest)
	}{
		{"unknown", func(r *NetRequest) { r.Client = 999999 }},
		{"file", func(r *NetRequest) { r.URL = "file:///private" }},
		{"credentials URL", func(r *NetRequest) { r.URL = "https://u:p@192.0.2.1/" }},
		{"document from an unknown document", func(r *NetRequest) { r.Dest = netload.DestDocument; r.Mode = "navigate"; r.Client = 999999 }},
		{"document with a frame parent", func(r *NetRequest) { r.Dest = netload.DestDocument; r.Mode = "navigate"; r.FrameParent = id }},
		{"document with a token and a client", func(r *NetRequest) { r.Dest = netload.DestDocument; r.Mode = "navigate"; r.NavToken = 1 }},
		{"document not navigate", func(r *NetRequest) { r.Dest = netload.DestDocument }},
		{"foreign parent", func(r *NetRequest) { r.Dest = netload.DestIframe; r.Mode = "navigate"; r.FrameParent = id + 1 }},
		{"mode", func(r *NetRequest) { r.Mode = "bad" }},
		{"credentials", func(r *NetRequest) { r.Credentials = "bad" }},
		{"method", func(r *NetRequest) { r.Method = "CONNECT" }},
		{"headers", func(r *NetRequest) { r.Header = http.Header{"X-Test": {"a\r\nb"}} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := base
			tc.edit(&r)
			if _, err := n.Build(r); err == nil {
				t.Fatal("accepted")
			}
		})
	}
	base.Header = http.Header{"cOoKiE": {"secret"}, "Host": {"bad"}, "Origin": {"bad"}, "Sec-Fetch-Site": {"same-origin"}, "Proxy-Test": {"bad"}, "X-Test": {"ok"}}
	q, err := n.Build(base)
	if err != nil || len(q.Header) != 1 || q.Header.Get("X-Test") != "ok" || q.Initiator.String() != u.String() || q.TopLevel.String() != u.String() {
		t.Fatalf("bad derivation: %+v %v", q, err)
	}
	other := NewNet(NewDocs(), nil)
	if _, err = other.Build(base); err == nil {
		t.Fatal("foreign tab")
	}
	// A navigation the page starts: its own authority, never the
	// browser's (an initiator, so no browser-class fetch).
	nav := NetRequest{Client: id, URL: "https://192.0.2.9/next", Dest: netload.DestDocument, Mode: "navigate", Credentials: "include"}
	q, err = n.Build(nav)
	if err != nil || q.Initiator == nil || q.Initiator.String() != u.String() || q.Referrer.String() != u.String() || q.TopLevel != nil {
		t.Fatalf("page navigation authority: %+v %v", q, err)
	}
	tok := n.IssueNavToken(u)
	r := NetRequest{URL: u.String(), Dest: netload.DestDocument, Mode: "navigate", Credentials: "include", NavToken: tok}
	if _, err = n.Build(r); err != nil {
		t.Fatal(err)
	}
	if _, err = n.Build(r); err == nil {
		t.Fatal("token reused")
	}
	d.Remove(id)
	if _, err = n.Build(base); err == nil {
		t.Fatal("removed document")
	}
}
func TestDo(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "sandbox")
		w.Write([]byte("hello"))
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	n := NewNet(NewDocs(), &netload.Loader{})
	resp, s, err := n.Do(context.Background(), NetRequest{URL: u.String(), Dest: netload.DestDocument, Mode: "navigate", Credentials: "include", NavToken: n.IssueNavToken(u)})
	if s != nil {
		defer s.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	d, ok := n.Docs.Get(DocID(resp.Client))
	if !ok || !d.Sandbox || d.Origin != "" || d.Top != d.ID {
		t.Fatalf("bad document: %+v", d)
	}
	q, err := n.Build(NetRequest{Client: d.ID, URL: u.String(), Mode: "cors", Credentials: "include"})
	if err != nil || q.Credentials != netload.CredentialsOmit || !q.CrossSiteAncestor || !q.NoReferrer {
		t.Fatalf("opaque authority %+v %v", q, err)
	}
}
func FuzzBuild(f *testing.F) {
	f.Add("https://192.0.2.1/", "GET", "cors", "include")
	f.Fuzz(func(t *testing.T, u, m, mode, cred string) {
		n := NewNet(NewDocs(), nil)
		n.Build(NetRequest{URL: u, Method: m, Mode: mode, Credentials: cred})
	})
}

func TestDocsBoundsAndCopies(t *testing.T) {
	d := NewDocs()
	u, _ := url.Parse("https://192.0.2.1/")
	id, err := d.add(Doc{URL: u, Origin: "https://192.0.2.1"})
	if err != nil {
		t.Fatal(err)
	}
	u.Host = "192.0.2.2"
	v, _ := d.Get(id)
	if v.URL.Host != "192.0.2.1" {
		t.Fatal("retained mutable URL")
	}
	v.URL.Host = "192.0.2.2"
	child, _ := d.add(Doc{URL: u, Parent: id})
	d.Remove(id)
	if _, ok := d.Get(child); ok {
		t.Fatal("descendant retained")
	}
	for i := 0; i < MaxDocs; i++ {
		if _, err = d.add(Doc{URL: u}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = d.add(Doc{URL: u}); err == nil {
		t.Fatal("unbounded table")
	}
}

// Navigation tokens are not predictable from one another, and a guess
// burns the token it hits.
func TestNavTokensRandom(t *testing.T) {
	n := NewNet(NewDocs(), nil)
	u, _ := url.Parse("https://192.0.2.1/")
	a, b := n.IssueNavToken(u), n.IssueNavToken(u)
	if a == 0 || b == 0 || b == a+1 || a == b+1 {
		t.Fatalf("tokens %d, %d look sequential", a, b)
	}
}

// A redirect to a huge URL is not recorded as a document: the parent's
// table must stay small.
func TestDocURLBounded(t *testing.T) {
	long := "/" + strings.Repeat("a", maxDocURL)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			http.Redirect(w, r, long, http.StatusFound)
			return
		}
		w.Write([]byte("hello"))
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL + "/")
	n := NewNet(NewDocs(), &netload.Loader{})
	resp, s, err := n.Do(context.Background(), NetRequest{URL: u.String(), Dest: netload.DestDocument, Mode: "navigate", Credentials: "include", NavToken: n.IssueNavToken(u)})
	if s != nil {
		s.Close()
	}
	if !errors.Is(err, ErrDenied) {
		t.Fatalf("document with a %d-byte URL: %v %v", len(long), resp, err)
	}
}

// A new top-level document revokes every earlier document and frame, and
// a navigation superseded by a newer one commits nothing.
func TestNavigationRevokes(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			<-release
		}
		w.Write([]byte("doc"))
	}))
	defer srv.Close()
	n := NewNet(NewDocs(), &netload.Loader{})
	nav := func(path string) (DocID, error) {
		u, _ := url.Parse(srv.URL + path)
		resp, s, err := n.Do(context.Background(), NetRequest{URL: u.String(), Dest: netload.DestDocument, Mode: "navigate", Credentials: "include", NavToken: n.IssueNavToken(u)})
		if s != nil {
			s.Close()
		}
		if err != nil {
			return 0, err
		}
		return DocID(resp.Client), nil
	}
	a, err := nav("/a")
	if err != nil {
		t.Fatal(err)
	}
	frameURL := srv.URL + "/frame"
	resp, s, err := n.Do(context.Background(), NetRequest{Client: a, FrameParent: a, URL: frameURL, Dest: netload.DestIframe, Mode: "navigate", Credentials: "include"})
	if s != nil {
		s.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	frame := DocID(resp.Client)
	b, err := nav("/b")
	if err != nil {
		t.Fatal(err)
	}
	for _, old := range []DocID{a, frame} {
		if _, err := n.Build(NetRequest{Client: old, URL: srv.URL + "/x", Mode: "no-cors", Credentials: "include"}); err == nil {
			t.Fatalf("document %d kept its authority after a new top-level document", old)
		}
	}
	if _, err := n.Build(NetRequest{Client: b, URL: srv.URL + "/x", Mode: "no-cors", Credentials: "include"}); err != nil {
		t.Fatal("the current document lost its authority:", err)
	}
	// A slow navigation overtaken by a fast one commits nothing.
	done := make(chan error, 1)
	go func() { _, err := nav("/slow"); done <- err }()
	for range 100 { // let /slow reach the server first
		time.Sleep(10 * time.Millisecond)
		n.mu.Lock()
		g := n.navGen
		n.mu.Unlock()
		if g >= 3 {
			break
		}
	}
	c, err := nav("/c")
	if err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-done; !errors.Is(err, ErrSuperseded) {
		t.Fatalf("superseded navigation: %v", err)
	}
	if _, err := n.Build(NetRequest{Client: c, URL: srv.URL + "/x", Mode: "no-cors", Credentials: "include"}); err != nil {
		t.Fatal("the newest document lost its authority to a late one:", err)
	}
}

// A page navigation built before a newer document committed (so its
// document is revoked) gets nothing when it then runs: the interleaving
// a compromised tab could aim for, forced here between Build and do.
func TestRevokedPageNavigationAfterBuild(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("doc")) }))
	defer srv.Close()
	n := NewNet(NewDocs(), &netload.Loader{})
	browserNav := func(path string) DocID {
		u, _ := url.Parse(srv.URL + path)
		resp, s, err := n.Do(context.Background(), NetRequest{URL: u.String(), Dest: netload.DestDocument, Mode: "navigate", Credentials: "include", NavToken: n.IssueNavToken(u)})
		if s != nil {
			s.Close()
		}
		if err != nil {
			t.Fatal(err)
		}
		return DocID(resp.Client)
	}
	a := browserNav("/a")
	r := NetRequest{Client: a, URL: srv.URL + "/from-a", Dest: netload.DestDocument, Mode: "navigate", Credentials: "include"}
	q, err := n.Build(r)
	if err != nil {
		t.Fatal(err)
	}
	b := browserNav("/b") // revokes a
	if _, s, err := n.do(context.Background(), r, q); err == nil {
		if s != nil {
			s.Close()
		}
		t.Fatal("a revoked document's navigation was fetched")
	}
	if _, err := n.Build(NetRequest{Client: b, URL: srv.URL + "/x", Mode: "no-cors", Credentials: "include"}); err != nil {
		t.Fatal("the newer document lost its authority:", err)
	}
}
