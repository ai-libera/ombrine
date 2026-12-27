package engine

import (
	"context"
	"errors"
	"net/url"

	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"browser/internal/origin"
	"browser/netload"
)

// PARSE-03: bounded CSP violation report delivery for report-uri,
// report-to (Reporting-Endpoints), deduplication, and no redirect following.
func TestCSPReportDelivery(t *testing.T) {
	t.Parallel()
	type received struct {
		path string
		ct   string
		body []byte
	}
	var (
		mu       sync.Mutex
		reports  []received
		redirHit bool
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/report-uri":
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("Content-Security-Policy", "img-src 'none'; report-uri /collect-legacy")
			w.Write([]byte(`<!doctype html><img src="/a.png"><img src="/a.png"><img src="/a.png">`))
		case "/report-to":
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("Reporting-Endpoints", `csp-ep="/collect-api"`)
			w.Header().Set("Content-Security-Policy", "img-src 'none'; report-uri /collect-legacy; report-to csp-ep")
			w.Write([]byte(`<!doctype html><img src="/b.png">`))
		case "/report-redirect":
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("Content-Security-Policy", "img-src 'none'; report-uri /redir")
			w.Write([]byte(`<!doctype html><img src="/c.png">`))
		case "/redir":
			http.Redirect(w, r, "/redir-target", http.StatusFound)
		case "/redir-target":
			mu.Lock()
			redirHit = true
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case "/collect-legacy", "/collect-api":
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			reports = append(reports, received{path: r.URL.Path, ct: r.Header.Get("Content-Type"), body: b})
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	waitForReports := func(want int) []received {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			mu.Lock()
			n := len(reports)
			mu.Unlock()
			if n >= want {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		mu.Lock()
		defer mu.Unlock()
		return append([]received(nil), reports...)
	}

	// 1. report-uri delivers application/csp-report and deduplicates repeated violations.
	tp := newWebPage(t)
	tp.load(srv.URL + "/report-uri")
	got := waitForReports(1)
	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	n1 := len(reports)
	mu.Unlock()
	if n1 != 1 {
		t.Fatalf("report-uri delivered %d reports for 3 identical violations, want 1", n1)
	}
	if got[0].path != "/collect-legacy" || got[0].ct != "application/csp-report" {
		t.Fatalf("legacy report path=%q ct=%q", got[0].path, got[0].ct)
	}
	var leg struct {
		CSPReport struct {
			EffectiveDirective string `json:"effective-directive"`
			BlockedURI         string `json:"blocked-uri"`
			Disposition        string `json:"disposition"`
		} `json:"csp-report"`
	}
	if err := json.Unmarshal(got[0].body, &leg); err != nil {
		t.Fatalf("bad JSON report %q: %v", got[0].body, err)
	}
	if leg.CSPReport.EffectiveDirective != "img-src" || !strings.HasSuffix(leg.CSPReport.BlockedURI, "/a.png") || leg.CSPReport.Disposition != "enforce" {
		t.Fatalf("unexpected legacy report body: %+v", leg.CSPReport)
	}

	// 2. report-to delivers application/reports+json and suppresses report-uri.
	mu.Lock()
	reports = nil
	mu.Unlock()
	tp.load(srv.URL + "/report-to")
	got = waitForReports(1)
	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	n2 := len(reports)
	mu.Unlock()
	if n2 != 1 {
		t.Fatalf("report-to delivered %d reports, want 1 (report-uri must be suppressed)", n2)
	}
	if got[0].path != "/collect-api" || got[0].ct != "application/reports+json" {
		t.Fatalf("reporting API path=%q ct=%q", got[0].path, got[0].ct)
	}

	// 3. Report POST never follows redirects.
	tp.load(srv.URL + "/report-redirect")
	time.Sleep(150 * time.Millisecond)
	mu.Lock()
	hit := redirHit
	mu.Unlock()
	if hit {
		t.Fatal("CSP report delivery followed a redirect")
	}
}

// PARSE-03: 'trusted-types-eval' allows eval/Function/string-timer only when
// require-trusted-types-for 'script' is enforced and a TrustedScript is passed.
func TestCSPTrustedTypesEval(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/with-tt":
			w.Header().Set("Content-Security-Policy", "script-src 'unsafe-inline' 'trusted-types-eval'; require-trusted-types-for 'script'")
			w.Write([]byte(`<!doctype html><script>
				const p = trustedTypes.createPolicy('p', { createScript: s => s });
				let out = [];
				try { out.push('trusted:' + eval(p.createScript('2 + 3'))); } catch (e) { out.push('trusted-err:' + e.name); }
				try { eval('2 + 3'); out.push('plain:ok'); } catch (e) { out.push('plain-err:' + e.name); }
				document.title = out.join(',');
			</script>`))
		case "/without-tt":
			w.Header().Set("Content-Security-Policy", "script-src 'unsafe-inline' 'trusted-types-eval'")
			w.Write([]byte(`<!doctype html><script>
				try { eval('2 + 3'); document.title = 'eval:ok'; } catch (e) { document.title = 'eval-err:' + e.name; }
			</script>`))
		}
	}))
	defer srv.Close()

	tp := newWebPage(t)
	readTitle := func() string {
		var s string
		tp.do(func(d *Doc) {
			if doc := d.Document(); doc != nil {
				s = doc.Title()
			}
		})
		return s
	}

	tp.load(srv.URL + "/with-tt")
	if got := readTitle(); got != "trusted:5,plain-err:EvalError" && got != "trusted:5,plain-err:TypeError" {
		t.Fatalf("/with-tt title = %q, want trusted:5 and plain-err", got)
	}

	tp.load(srv.URL + "/without-tt")
	if got := readTitle(); got != "eval-err:EvalError" {
		t.Fatalf("/without-tt title = %q, want eval-err:EvalError", got)
	}
}

func TestCSPReportNetworkPolicy(t *testing.T) {
	t.Parallel()
	cookies := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookies <- r.Header.Get("Cookie")
	}))
	defer srv.Close()
	ep, _ := url.Parse(srv.URL)
	jar := netload.NewCookieJar()
	jar.SetCookies(ep, []*http.Cookie{{Name: "sid", Value: "control", Path: "/"}})
	ld := &netload.Loader{Jar: jar}
	for _, tc := range []struct {
		name, source, want string
	}{
		{"same", srv.URL, "sid=control"},
		{"cross", "http://127.0.0.1:8000", ""},
		{"opaque", srv.URL, ""},
	} {
		src, _ := url.Parse(tc.source)
		ds := &docState{url: src, org: origin.FromURL(src), addrSpace: netload.AddressLoopback}
		if tc.name == "opaque" {
			ds.org = origin.NewOpaque()
		}
		req := ds.cspReportRequest(ep, "application/csp-report", []byte("{}"))
		if _, err := ld.Fetch(t.Context(), req); err != nil {
			t.Fatal(err)
		}
		if got := <-cookies; got != tc.want {
			t.Errorf("%s cookie = %q, want %q", tc.name, got, tc.want)
		}
	}
	src, _ := url.Parse("http://public.example/")
	ds := &docState{url: src, org: origin.FromURL(src), addrSpace: netload.AddressPublic}
	req := ds.cspReportRequest(ep, "application/csp-report", []byte("{}"))
	if _, err := ld.Fetch(t.Context(), req); !errors.Is(err, netload.ErrLocalNetworkAccess) {
		t.Errorf("public to loopback = %v", err)
	}
	ds.url, ds.org, ds.addrSpace = ep, origin.FromURL(ep), netload.AddressLoopback
	large := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(make([]byte, cspReportMaxResp+1))
	}))
	defer large.Close()
	target, _ := url.Parse(large.URL + "/large")
	req = ds.cspReportRequest(target, "application/csp-report", []byte("{}"))
	if _, err := ld.Fetch(t.Context(), req); !errors.Is(err, netload.ErrTooLarge) {
		t.Errorf("oversized response = %v", err)
	}
}

func TestCSPReportSaturationAndCancel(t *testing.T) {
	t.Parallel()
	started := make(chan struct{}, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		started <- struct{}{}
		select {
		case <-r.Context().Done():
		case <-time.After(6 * time.Second):
		}
	}))
	defer srv.Close()
	ep, _ := url.Parse(srv.URL)
	ds := &docState{url: ep, org: origin.FromURL(ep), addrSpace: netload.AddressLoopback}
	req := ds.cspReportRequest(ep, "application/csp-report", []byte("{}"))
	ld := &netload.Loader{}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	slots := make(chan struct{}, 1)
	if !queueCSPReport(ctx, ld, req, slots) {
		t.Fatal("first report dropped")
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("report never started")
	}
	if queueCSPReport(ctx, ld, req, slots) {
		t.Error("accepted a report while saturated")
	}
	cancel()
	select {
	case slots <- struct{}{}:
	case <-time.After(2 * time.Second):
		t.Error("cancellation did not release slot")
	}
}

func TestCSPReportSrcdocEndpoint(t *testing.T) {
	t.Parallel()
	got := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/collect" && r.Method == http.MethodPost {
			select {
			case got <- struct{}{}:
			default:
			}
			return
		}
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("Reporting-Endpoints", `group="/collect"`)
		w.Header().Set("Content-Security-Policy", "script-src 'none'; report-to group")
		w.Write([]byte(`<!doctype html><iframe srcdoc="<script>0</script>"></iframe>`))
	}))
	defer srv.Close()
	tp := newWebPage(t)
	tp.load(srv.URL + "/")
	tp.settle()
	select {
	case <-got:
	case <-time.After(3 * time.Second):
		t.Fatal("srcdoc did not use creator's reporting endpoint")
	}
}
