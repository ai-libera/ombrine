package secfetch

import (
	"net/http"
	"strings"
	"testing"

	"browser/netload"
)

// An A -> B -> A redirect chain stays cross-site on the last hop:
// Sec-Fetch-Site is cross-site and SameSite=Strict cookies stay home,
// although secfetch follows the redirects itself.
func TestRedirectChainBackToInitiatorStaysCrossSite(t *testing.T) {
	var gotSite, gotCookie string
	var aURL string
	b := newSite(t, func(s *site, w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, aURL+"/target", http.StatusFound)
	})
	a := newSite(t, func(s *site, w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/set" {
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: "secret", Path: "/", SameSite: http.SameSiteStrictMode})
			w.Write([]byte("ok"))
			return
		}
		gotSite, gotCookie = r.Header.Get("Sec-Fetch-Site"), r.Header.Get("Cookie")
		w.Write([]byte("done"))
	})
	aURL = a.URL
	bURL := strings.Replace(b.URL, "127.0.0.1", "localhost", 1) // another site
	l := netload.NewLoader()
	l.Jar = netload.NewCookieJar()
	au, ao := mustURL(t, aURL+"/"), originOf(t, aURL)
	if _, err := fetch(t, l, Request{URL: mustURL(t, aURL+"/set"), Dest: netload.DestEmpty,
		Mode: CORS, Credentials: CredInclude, Origin: ao, Initiator: au, TopLevel: au}); err != nil {
		t.Fatal(err)
	}
	// same-site control: the cookie is sent without the detour
	if _, err := fetch(t, l, Request{URL: mustURL(t, aURL+"/direct"), Dest: netload.DestEmpty,
		Mode: NoCORS, Credentials: CredInclude, Origin: ao, Initiator: au, TopLevel: au}); err != nil {
		t.Fatal(err)
	}
	if gotSite != "same-origin" || !strings.Contains(gotCookie, "sid=secret") {
		t.Fatalf("direct: Sec-Fetch-Site=%q Cookie=%q, want same-origin with the cookie", gotSite, gotCookie)
	}
	gotSite, gotCookie = "", ""
	if _, err := fetch(t, l, Request{URL: mustURL(t, bURL+"/bounce"), Dest: netload.DestEmpty,
		Mode: NoCORS, Credentials: CredInclude, Redirect: netload.RedirectFollow,
		Origin: ao, Initiator: au, TopLevel: au}); err != nil {
		t.Fatal(err)
	}
	if gotSite != "cross-site" {
		t.Errorf("A->B->A: Sec-Fetch-Site=%q, want cross-site", gotSite)
	}
	if strings.Contains(gotCookie, "sid=") {
		t.Errorf("A->B->A: SameSite=Strict cookie sent: %q", gotCookie)
	}
}

// A CORS preflight says Sec-Fetch-Mode: cors and Sec-Fetch-Dest: empty,
// whatever the destination of the request it guards.
func TestPreflightFetchMetadata(t *testing.T) {
	var mode, dest string
	b := newSite(t, func(s *site, w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		if r.Method == "OPTIONS" {
			mode, dest = r.Header.Get("Sec-Fetch-Mode"), r.Header.Get("Sec-Fetch-Dest")
			w.Header().Set("Access-Control-Allow-Headers", "x-test")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Write([]byte("ok"))
	})
	au := mustURL(t, "http://127.0.0.1:1/")
	bURL := strings.Replace(b.URL, "127.0.0.1", "localhost", 1)
	if _, err := fetch(t, netload.NewLoader(), Request{URL: mustURL(t, bURL+"/mod.js"), Dest: netload.DestScript,
		Mode: CORS, Credentials: CredOmit, Origin: originOf(t, au.String()), Initiator: au, TopLevel: au,
		UnsafeHeaders: []string{"x-test"}, Header: http.Header{"X-Test": {"1"}}}); err != nil {
		t.Fatal(err)
	}
	if mode != "cors" || dest != "empty" {
		t.Fatalf("preflight Sec-Fetch-Mode=%q Sec-Fetch-Dest=%q, want cors, empty", mode, dest)
	}
}
