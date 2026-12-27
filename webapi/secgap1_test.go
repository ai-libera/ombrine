package webapi_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"browser/internal/coi"
	"browser/internal/origin"
	"browser/netload"
	"browser/webapi"
	"browser/webapi/webapitest"
)

// TestSecGap1ProtocolHandlerValidation verifies BASE-03:
// navigator.registerProtocolHandler and unregisterProtocolHandler are
// [SecureContext]-only and enforce HTML §8.9.1.2 scheme, placeholder,
// URL and same-origin validation instead of being unguarded no-ops.
func TestSecGap1ProtocolHandlerValidation(t *testing.T) {
	// 1. Insecure context: methods must not be exposed.
	insec := webapitest.New(t, "<body>", webapitest.Options{URL: "http://insecure.example/"})
	insec.Expect(`typeof navigator.registerProtocolHandler + "|" + typeof navigator.unregisterProtocolHandler`, "undefined|undefined")

	// 2. Secure context: enforce all standard error checks.
	sec := webapitest.New(t, "<body>", webapitest.Options{URL: "https://app.example/dir/page.html"})
	sec.Run(`
		function check(fn) {
			try { fn(); return "ok"; }
			catch (e) { return e.name; }
		}
	`)
	for _, m := range []string{"registerProtocolHandler", "unregisterProtocolHandler"} {
		// Too few arguments -> TypeError
		sec.Expect(`check(function(){ navigator.`+m+`("mailto") })`, "TypeError")
		// Disallowed schemes -> SecurityError
		for _, bad := range []string{"foo", "http", "https", "javascript", "file", "web+", "web+123", "web+a_b", "web+a-b"} {
			sec.Expect(`check(function(){ navigator.`+m+`("`+bad+`", "https://app.example/h?u=%s") })`, "SecurityError")
		}
		// Missing %s placeholder -> SyntaxError
		sec.Expect(`check(function(){ navigator.`+m+`("mailto", "https://app.example/h") })`, "SyntaxError")
		// Invalid URL -> SyntaxError
		sec.Expect(`check(function(){ navigator.`+m+`("mailto", "http://[%s") })`, "SyntaxError")
		// Non-HTTP(S) URL -> SecurityError
		sec.Expect(`check(function(){ navigator.`+m+`("mailto", "javascript:%s") })`, "SecurityError")
		sec.Expect(`check(function(){ navigator.`+m+`("mailto", "data:text/plain,%s") })`, "SecurityError")
		// Cross-origin URL -> SecurityError
		sec.Expect(`check(function(){ navigator.`+m+`("mailto", "https://evil.example/h?u=%s") })`, "SecurityError")
		// Valid safelisted and web+ schemes with same-origin relative/absolute %s URLs -> ok
		sec.Expect(`check(function(){ navigator.`+m+`("mailto", "/handle?u=%s") })`, "ok")
		sec.Expect(`check(function(){ navigator.`+m+`("MAILTO", "https://app.example/handle?u=%s") })`, "ok")
		sec.Expect(`check(function(){ navigator.`+m+`("web+custom", "https://app.example/handle?u=%s") })`, "ok")
	}

	// 3. Opaque origin (e.g. sandboxed https iframe) fails same-origin check.
	op := webapitest.New(t, "<body>", webapitest.Options{URL: "https://app.example/"})
	op.W.SetEffectiveOrigin(origin.NewOpaque())
	op.Expect(`(function(){ try { navigator.registerProtocolHandler("mailto", "https://app.example/?u=%s"); return "ok"; } catch (e) { return e.name; } })()`, "SecurityError")
}

// TestSecGap1ClassicScriptMIMESecurity verifies FETCH-03 in webapi:
// classic scripts fetched through Window.fetchScript enforce nosniff and
// block image/audio/video/csv, and classic workers / importScripts block
// image/audio/video/csv on non-HTTP schemes (data:, blob:).
func TestSecGap1ClassicScriptMIMESecurity(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/img.js":
			w.Header().Set("Content-Type", "image/png")
			w.Write([]byte("log.push('BAD-IMG')"))
		case "/csv.js":
			w.Header().Set("Content-Type", "text/csv")
			w.Write([]byte("log.push('BAD-CSV')"))
		case "/nosniff.js":
			w.Header().Set("Content-Type", "text/plain")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Write([]byte("log.push('BAD-NOSNIFF')"))
		case "/plain.js":
			w.Header().Set("Content-Type", "text/plain")
			w.Write([]byte("log.push('OK-PLAIN')"))
		case "/ok.js":
			w.Header().Set("Content-Type", "text/javascript")
			w.Write([]byte("log.push('OK-JS')"))
		}
	}))
	defer srv.Close()

	ld := netload.NewLoader()
	ld.AllowPrivateNetwork = true
	e := webapitest.New(t, "<body>", webapitest.Options{URL: srv.URL + "/page", Loader: ld, Window: webapi.Options{MaxWorkers: 4}})
	e.Run(`var log = [], done = 0;
		["/img.js", "/csv.js", "/nosniff.js", "/plain.js", "/ok.js"].forEach(function(p) {
			var s = document.createElement("script");
			s.src = p;
			s.onload = function() { log.push("load:" + p); done++; };
			s.onerror = function() { log.push("err:" + p); done++; };
			document.body.appendChild(s);
		});
	`)
	if !e.WaitJS(5*time.Second, "done >= 5") {
		t.Fatalf("timeout waiting for scripts: log=%s", e.String("log.join(',')"))
	}
	got := e.String("log.join(',')")
	for _, forbidden := range []string{"BAD-IMG", "BAD-CSV", "BAD-NOSNIFF", "load:/img.js", "load:/csv.js", "load:/nosniff.js"} {
		if strings.Contains(got, forbidden) {
			t.Errorf("blocked classic script ran or loaded (%s): %s", forbidden, got)
		}
	}
	for _, want := range []string{"err:/img.js", "err:/csv.js", "err:/nosniff.js", "OK-PLAIN", "OK-JS"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing expected %s in %s", want, got)
		}
	}

	// Non-HTTP classic workers & importScripts (data: and blob: with image/csv).
	e.Run(`var wlog = [];
		function runW(label, url) {
			var w = new Worker(url);
			w.onmessage = function(ev) { wlog.push(label + ":msg:" + ev.data); };
			w.onerror = function() { wlog.push(label + ":err"); };
		}
		runW("data-img", "data:image/png,postMessage('BAD')");
		runW("data-csv", "data:text/csv,postMessage('BAD')");
		runW("blob-img", URL.createObjectURL(new Blob(["postMessage('BAD')"], {type: "image/png"})));
		runW("data-ok", "data:text/javascript,try{importScripts('data:text/csv,var x=1');postMessage('BAD-IMP')}catch(e){postMessage('OK-IMP:'+e.name)}");
	`)
	if !e.WaitJS(5*time.Second, "wlog.length >= 4") {
		t.Fatalf("timeout waiting for workers: %s", e.String("wlog.join(',')"))
	}
	wgot := e.String("wlog.join(',')")
	if strings.Contains(wgot, "BAD") {
		t.Errorf("blocked non-HTTP worker/importScripts executed: %s", wgot)
	}
	for _, want := range []string{"data-img:err", "data-csv:err", "blob-img:err", "data-ok:msg:OK-IMP:"} {
		if !strings.Contains(wgot, want) {
			t.Errorf("missing expected %s in %s", want, wgot)
		}
	}
}

// TestSecGap1CORPRedirectHop verifies FETCH-03: Cross-Origin-Resource-Policy
// is enforced on cross-origin redirect responses before following the
// redirect (even if the redirect leads back to a same-origin URL).
func TestSecGap1CORPRedirectHop(t *testing.T) {
	var targetHits, okHits, coepHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redir-so":
			// Cross-origin redirect with CORP: same-origin -> back to 127.0.0.1
			w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
			http.Redirect(w, r, "http://"+strings.Replace(r.Host, "localhost", "127.0.0.1", 1)+"/target-blocked", http.StatusFound)
		case "/redir-ok":
			w.Header().Set("Cross-Origin-Resource-Policy", "cross-origin")
			http.Redirect(w, r, "http://"+strings.Replace(r.Host, "localhost", "127.0.0.1", 1)+"/target-ok", http.StatusFound)
		case "/redir-nocorp":
			http.Redirect(w, r, "http://"+strings.Replace(r.Host, "localhost", "127.0.0.1", 1)+"/target-coep", http.StatusFound)
		case "/target-blocked":
			targetHits.Add(1)
			w.Write([]byte("secret"))
		case "/target-ok":
			okHits.Add(1)
			w.Write([]byte("ok"))
		case "/target-coep":
			coepHits.Add(1)
			w.Write([]byte("coep"))
		}
	}))
	defer srv.Close()
	cross := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)

	// Without COEP: CORP: same-origin on redirect hop blocks before reaching target.
	e := coiEnv(t, srv, webapi.Options{})
	e.Run(`
		fetch("` + cross + `/redir-so", {mode: "no-cors"}).then(function(){ log.push("so:ok") }, function(){ log.push("so:blocked") });
		fetch("` + cross + `/redir-ok", {mode: "no-cors"}).then(function(){ log.push("ok:ok") }, function(){ log.push("ok:blocked") });
	`)
	got := coiWait(t, e, 2)
	if !strings.Contains(got, "so:blocked") || !strings.Contains(got, "ok:ok") {
		t.Errorf("redirect CORP without COEP: %q", got)
	}
	if targetHits.Load() != 0 {
		t.Errorf("CORP-blocked redirect still fetched target (%d hits)", targetHits.Load())
	}
	if okHits.Load() != 1 {
		t.Errorf("control redirect did not reach target (%d hits)", okHits.Load())
	}

	// With COEP: require-corp: cross-origin redirect without CORP blocks before reaching target.
	e2 := coiEnv(t, srv, webapi.Options{EmbedderPolicy: coi.EmbedderPolicy{Value: coi.EmbedderRequireCORP}})
	e2.Run(`fetch("` + cross + `/redir-nocorp", {mode: "no-cors"}).then(function(){ log.push("coep:ok") }, function(){ log.push("coep:blocked") });`)
	if got2 := coiWait(t, e2, 1); got2 != "coep:blocked" {
		t.Errorf("redirect without CORP under require-corp: %q", got2)
	}
	if coepHits.Load() != 0 {
		t.Errorf("COEP-blocked redirect still fetched target (%d hits)", coepHits.Load())
	}
}
