package webapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"browser/netload"
)

func TestModulePartitionLimit(t *testing.T) {
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) }))
	s.EnableHTTP2 = true
	s.StartTLS()
	defer s.Close()
	l := netload.NewLoader()
	l.Client = s.Client()
	l.AllowPrivateNetwork = true
	u, _ := netload.ParseURL(s.URL)
	a, _ := netload.ParseURL("https://a.example/")
	b, _ := netload.ParseURL("https://b.example/")
	req := netload.Request{URL: u, Initiator: a, TopLevel: a, Dest: netload.DestScript}
	if _, err := l.Fetch(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if n := moduleFetchLimit(l, &req); n != modFetchConcurrency {
		t.Errorf("own partition limit %d", n)
	}
	req.TopLevel = b
	if n := moduleFetchLimit(l, &req); n != modFetchPerHost {
		t.Errorf("other partition limit %d", n)
	}
}
