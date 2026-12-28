package broker

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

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
		{"document", func(r *NetRequest) { r.Dest = netload.DestDocument; r.Mode = "navigate" }},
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
