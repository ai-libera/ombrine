package ui

import (
	"crypto/x509"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"browser/contentblock"
	"browser/engine"
	"browser/netload"
	"browser/profile"
)

func TestRootFilterListDownloads(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.Write([]byte("[Adblock Plus 2.0]\n||ads.example.test^\n"))
	}))
	defer s.Close()
	p := profile.OpenInMemory()
	defer p.Close()
	l := contentblock.ListLoader(p)
	l.AllowPrivateNetwork = true
	l.Net.SetExtraRoots([]*x509.Certificate{s.Certificate()})
	fetch := contentblock.HTTPFetcher(l)
	for _, off := range []bool{false, true, false} {
		if err := p.SetRootEnabled(netload.RootID(s.Certificate()), !off); err != nil {
			t.Fatal(err)
		}
		_, err := fetch(t.Context(), s.URL)
		if (err != nil) != off || errors.Is(err, netload.ErrRootDisabled) != off {
			t.Fatalf("off=%v: %v", off, err)
		}
	}
}

func TestCertificateChainLink(t *testing.T) {
	b := new(Browser)
	b.pop.url = "https://example.test/"
	b.pop.tab = &tab{url: b.pop.url, page: new(engine.Page)}
	for _, item := range b.siteInfoItems() {
		if item.id == "certificates" && item.act != nil {
			return
		}
	}
	t.Fatal("no chain link")
}
