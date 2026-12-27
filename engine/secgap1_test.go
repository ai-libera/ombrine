package engine

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"browser/profile"
)

var secGapEvalSeq atomic.Int64

// secGapEval reads a JS string expression on tp's top document via console.log.
func secGapEval(tp *testPage, expr string) string {
	tag := fmt.Sprintf("SECGAP%d:", secGapEvalSeq.Add(1))
	tp.Eval("console.log('" + tag + "' + (" + expr + "))")
	tp.waitFor("eval "+tag, func(*Doc) bool {
		for _, ln := range tp.logs.get("") {
			if strings.Contains(ln, tag) {
				return true
			}
		}
		return false
	})
	for _, ln := range tp.logs.get("") {
		if _, val, ok := strings.Cut(ln, tag); ok {
			return val
		}
	}
	return ""
}

// TestSecGap1SandboxedJSURLBlocked verifies NAV-01: a sandboxed iframe
// without allow-scripts (even with allow-same-origin) must not execute
// a javascript: URL in a same-origin parent/target via a link or form.
func TestSecGap1SandboxedJSURLBlocked(t *testing.T) {
	sites := newReSites(t, map[string]reRoute{
		"A/parent-block": {body: `<!doctype html>
			<script>window.pwned = "no";</script>
			<iframe id=f sandbox="allow-same-origin allow-forms allow-top-navigation" src="{A}/child"></iframe>`},
		"A/parent-allow": {body: `<!doctype html>
			<script>window.pwned = "no";</script>
			<iframe id=f sandbox="allow-same-origin allow-scripts allow-top-navigation" src="{A}/child"></iframe>`},
		"A/child": {body: `<!doctype html>
			<a id=lnk href="javascript:window.pwned='YES'" target="_parent">run</a>
			<form id=fm action="javascript:window.pwned='FORM'" target="_parent"><button id=sub type=submit>go</button></form>`},
	})

	// 1. Without allow-scripts: javascript: targeting _parent must be blocked.
	tp := newWebPage(t)
	tp.load(sites.A.URL + "/parent-block")
	tp.waitFor("child loaded", func(d *Doc) bool {
		return len(d.ds.childFrames()) == 1 && d.ds.childFrames()[0].loadFired
	})
	tp.do(func(d *Doc) {
		ch := d.ds.childFrames()[0]
		lnk := ch.doc.GetElementByID("lnk")
		if lnk == nil {
			t.Fatal("missing link in child")
		}
		ch.followLink(lnk, false)
		fm := ch.doc.GetElementByID("fm")
		if fm == nil {
			t.Fatal("missing form in child")
		}
		ch.submitForm(fm, nil, false)
	})
	reSettle(tp)
	if got := secGapEval(tp, "window.pwned"); got != "no" {
		t.Errorf("sandbox without allow-scripts ran javascript: in parent: window.pwned=%q", got)
	}

	// 2. Control: with allow-scripts + allow-same-origin, javascript: runs.
	tp2 := newWebPage(t)
	tp2.load(sites.A.URL + "/parent-allow")
	tp2.waitFor("child loaded", func(d *Doc) bool {
		return len(d.ds.childFrames()) == 1 && d.ds.childFrames()[0].loadFired
	})
	tp2.do(func(d *Doc) {
		ch := d.ds.childFrames()[0]
		ch.followLink(ch.doc.GetElementByID("lnk"), false)
	})
	reSettle(tp2)
	if got := secGapEval(tp2, "window.pwned"); got != "YES" {
		t.Errorf("control: sandbox with allow-scripts did not run javascript: in parent: window.pwned=%q", got)
	}
}

// TestSecGap1OpaqueOpenerInitiator verifies NAV-01: a sandboxed
// (opaque-origin) frame opening a new tab to a same-host URL must not
// pass its document URL as a same-site initiator (no SameSite=Strict
// cookies, Sec-Fetch-Site: cross-site, no Referer).
func TestSecGap1OpaqueOpenerInitiator(t *testing.T) {
	t.Parallel()
	sites := newReSites(t, map[string]reRoute{
		"A/set": {fn: func(w http.ResponseWriter, r *http.Request) {
			http.SetCookie(w, &http.Cookie{Name: "strict", Value: "1", Path: "/", SameSite: http.SameSiteStrictMode})
			http.SetCookie(w, &http.Cookie{Name: "lax", Value: "1", Path: "/", SameSite: http.SameSiteLaxMode})
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "set")
		}},
		"A/host": {body: `<!doctype html>
			<iframe sandbox="allow-scripts allow-popups" src="{A}/sandboxed"></iframe>`},
		"A/sandboxed": {body: `<!doctype html>
			<a id=go href="{A}/dest" target="_blank">open</a>`},
		"A/dest": {body: `<!doctype html><title>dest</title>`},
	})
	var mu sync.Mutex
	var reqs []NewTabRequest
	tp := newWebPage(t, func(c *Config) {
		c.OnNewTab = func(r NewTabRequest) { mu.Lock(); reqs = append(reqs, r); mu.Unlock() }
	})
	tp.load(sites.A.URL + "/set")
	tp.load(sites.A.URL + "/host")
	tp.waitFor("sandboxed frame loaded", func(d *Doc) bool {
		return len(d.ds.childFrames()) == 1 && d.ds.childFrames()[0].loadFired
	})
	tp.do(func(d *Doc) {
		ch := d.ds.childFrames()[0]
		ch.notifyActivation()
		ch.followLink(ch.doc.GetElementByID("go"), false)
	})
	waitUntil(t, "OnNewTab from opaque opener", func() bool { mu.Lock(); defer mu.Unlock(); return len(reqs) == 1 })
	mu.Lock()
	r := reqs[0]
	mu.Unlock()
	if r.Initiator != "about:blank" || r.ReferrerPolicy != "no-referrer" {
		t.Fatalf("opaque opener passed non-opaque NewTabRequest: %+v", r)
	}
	tab := newTestPage(t, false, func(c *Config) { c.Loader = tp.loader })
	tab.NavigateNewTab(r)
	tab.waitFor("dest loaded", func(d *Doc) bool { return strings.HasSuffix(d.URL(), "/dest") && d.Loaded() })
	got := sites.seen("A", "GET", "/dest")
	if len(got) != 1 {
		t.Fatalf("dest requests: %v", got)
	}
	if ck := got[0].hdr.Get("Cookie"); strings.Contains(ck, "strict=1") {
		t.Errorf("opaque opener sent SameSite=Strict cookie: %q", ck)
	}
	if sfs := got[0].hdr.Get("Sec-Fetch-Site"); sfs != "cross-site" {
		t.Errorf("opaque opener Sec-Fetch-Site = %q, want cross-site", sfs)
	}
	if ref := got[0].hdr.Get("Referer"); ref != "" {
		t.Errorf("opaque opener leaked Referer %q", ref)
	}
}

// TestSecGap1HistoryTraversalInitiatorAndReferrer verifies NAV-01 and
// FETCH-01:
//   - page-initiated history.back() from a cross-site page carries that
//     page as initiator (Sec-Fetch-Site: cross-site, no Sec-Fetch-User,
//     no SameSite=Strict cookies);
//   - browser Back and Reload keep browser-initiated Fetch Metadata and
//     preserve the entry's original Referer (and document.referrer).
func TestSecGap1HistoryTraversalInitiatorAndReferrer(t *testing.T) {
	sites := newReSites(t, map[string]reRoute{
		"A/set": {fn: func(w http.ResponseWriter, r *http.Request) {
			http.SetCookie(w, &http.Cookie{Name: "strict", Value: "1", Path: "/", SameSite: http.SameSiteStrictMode})
			http.SetCookie(w, &http.Cookie{Name: "lax", Value: "1", Path: "/", SameSite: http.SameSiteLaxMode})
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "ok")
		}},
		"A/start": {
			hdr:  map[string]string{"Cache-Control": "no-store"},
			body: `<!doctype html><a id=go href="{A}/mid">mid</a>`,
		},
		"A/mid": {
			hdr:  map[string]string{"Cache-Control": "no-store"},
			body: `<!doctype html><a id=next href="{BL}/end">end</a><script>console.log('midref:' + document.referrer)</script>`,
		},
		"B/end": {
			hdr:  map[string]string{"Cache-Control": "no-store"},
			body: `<!doctype html><title>end</title>`,
		},
	})
	oldBF := bfEnabled
	bfEnabled = false
	defer func() { bfEnabled = oldBF }()

	tp := newWebPage(t)
	tp.load(sites.A.URL + "/set")
	tp.load(sites.A.URL + "/start")
	tp.click("go")
	tp.waitFor("mid initial", func(d *Doc) bool { return strings.HasSuffix(d.URL(), "/mid") && d.Loaded() })
	tp.click("next")
	tp.waitFor("end loaded", func(d *Doc) bool { return strings.HasSuffix(d.URL(), "/end") && d.Loaded() })

	// 1. Cross-site page calls history.back(): page-initiated traversal!
	tp.Eval(`history.back()`)
	tp.waitFor("mid via history.back", func(d *Doc) bool {
		return strings.HasSuffix(d.URL(), "/mid") && d.Loaded() && len(sites.seen("A", "GET", "/mid")) >= 2
	})
	got := sites.seen("A", "GET", "/mid")
	backReq := got[1]
	if sfs := backReq.hdr.Get("Sec-Fetch-Site"); sfs != "cross-site" {
		t.Errorf("history.back() from cross-site: Sec-Fetch-Site=%q, want cross-site", sfs)
	}
	if sfu := backReq.hdr.Get("Sec-Fetch-User"); sfu != "" {
		t.Errorf("history.back() sent Sec-Fetch-User=%q", sfu)
	}
	if ck := backReq.hdr.Get("Cookie"); strings.Contains(ck, "strict=1") {
		t.Errorf("history.back() from cross-site sent SameSite=Strict cookie: %q", ck)
	}
	if ref := backReq.hdr.Get("Referer"); ref != sites.A.URL+"/start" {
		t.Errorf("history.back() Referer=%q, want original %q", ref, sites.A.URL+"/start")
	}

	// 2. Browser Reload preserves the original Referer and document.referrer.
	tp.Reload()
	tp.waitFor("mid reloaded", func(d *Doc) bool {
		return strings.HasSuffix(d.URL(), "/mid") && d.Loaded() && len(sites.seen("A", "GET", "/mid")) >= 3
	})
	relReq := sites.seen("A", "GET", "/mid")[2]
	if ref := relReq.hdr.Get("Referer"); ref != sites.A.URL+"/start" {
		t.Errorf("Reload Referer=%q, want %q", ref, sites.A.URL+"/start")
	}
	if gotRef := secGapEval(tp, "document.referrer"); gotRef != sites.A.URL+"/start" {
		t.Errorf("Reload document.referrer=%q, want %q", gotRef, sites.A.URL+"/start")
	}

	// 3. Browser Forward -> Browser Back carries browser Fetch Metadata + original Referer.
	tp.Forward()
	tp.waitFor("end again", func(d *Doc) bool { return strings.HasSuffix(d.URL(), "/end") && d.Loaded() })
	tp.Back()
	tp.waitFor("mid via user Back", func(d *Doc) bool {
		return strings.HasSuffix(d.URL(), "/mid") && d.Loaded() && len(sites.seen("A", "GET", "/mid")) >= 4
	})
	userBack := sites.seen("A", "GET", "/mid")[3]
	if sfs := userBack.hdr.Get("Sec-Fetch-Site"); sfs != "none" {
		t.Errorf("user Back Sec-Fetch-Site=%q, want none", sfs)
	}
	if sfu := userBack.hdr.Get("Sec-Fetch-User"); sfu != "?1" {
		t.Errorf("user Back Sec-Fetch-User=%q, want ?1", sfu)
	}
	if ref := userBack.hdr.Get("Referer"); ref != sites.A.URL+"/start" {
		t.Errorf("user Back Referer=%q, want %q", ref, sites.A.URL+"/start")
	}
}

// TestSecGap1WindowOpenNoReferrer verifies FETCH-01: window.open with
// "noreferrer" omits Referer on the opened tab.
func TestSecGap1WindowOpenNoReferrer(t *testing.T) {
	s := newRefServer(t, map[string]refPage{
		"/opener": {body: `<!doctype html><body><button id=b1>nr</button><button id=b2>ref</button>
			<script>
				document.getElementById('b1').onclick = function() {
					window.__r1 = window.open(location.origin + '/dest?k=nr', '_blank', 'noreferrer');
				};
				document.getElementById('b2').onclick = function() {
					window.__r2 = window.open(location.origin + '/dest?k=ref', '_blank');
				};
			</script></body>`},
		"/dest": {body: `<!doctype html><title>dest</title>`},
	})
	var mu sync.Mutex
	var reqs []NewTabRequest
	tp := newWebPage(t, func(c *Config) {
		c.OnNewTab = func(r NewTabRequest) { mu.Lock(); reqs = append(reqs, r); mu.Unlock() }
	})
	tp.load(s.URL + "/opener")
	tp.click("b1")
	waitUntil(t, "noreferrer tab", func() bool { mu.Lock(); defer mu.Unlock(); return len(reqs) == 1 })
	tp.click("b2")
	waitUntil(t, "control tab", func() bool { mu.Lock(); defer mu.Unlock(); return len(reqs) == 2 })

	if got := secGapEval(tp, "String(window.__r1)"); got != "null" {
		t.Errorf("window.open(..., 'noreferrer') returned %q, want null", got)
	}
	for i, r := range reqs {
		tab := newTestPage(t, false, func(c *Config) { c.Loader = tp.loader })
		tab.NavigateNewTab(r)
		key := "nr"
		if i == 1 {
			key = "ref"
		}
		tab.waitRef(s, key)
	}
	s.expect(t, map[string]string{
		"nr":  "-",
		"ref": "SELF/opener",
	})
}

// TestSecGap1CSSReferrerAndPolicy verifies FETCH-01: requests initiated
// by an external stylesheet (@import, url() image, @font-face) use the
// stylesheet's URL as referrer under the stylesheet's Referrer-Policy.
func TestSecGap1CSSReferrerAndPolicy(t *testing.T) {
	t.Parallel()
	s := newRefServer(t, map[string]refPage{
		"/page": {
			hdr:  map[string]string{"Referrer-Policy": "unsafe-url"},
			body: `<!doctype html><head><link rel=stylesheet href="/dir/s1.css"><link rel=stylesheet href="/dir/s2.css"></head><body><div class="a">Hello</div><div class="b">World</div></body>`,
		},
		"/dir/s1.css": {
			body: `@import url("/imp1.css?k=imp1");
				@font-face { font-family: F1; src: url("/f1.woff2?k=font1"); }
				.a { background-image: url("/bg1.png?k=bg1"); font-family: F1; }`,
		},
		"/dir/s2.css": {
			hdr: map[string]string{"Referrer-Policy": "no-referrer"},
			body: `@import url("/imp2.css?k=imp2");
				@font-face { font-family: F2; src: url("/f2.woff2?k=font2"); }
				.b { background-image: url("/bg2.png?k=bg2"); font-family: F2; }`,
		},
		"/imp1.css": {body: ``},
		"/imp2.css": {body: ``},
	})
	tp := newWebPage(t)
	tp.load(s.URL + "/page")
	// Trigger paint/layout so background image and font are requested.
	tp.do(func(d *Doc) { d.ds.p.renderStep() })
	tp.waitRef(s, "imp1", "imp2", "bg1", "bg2", "font1", "font2")
	s.expect(t, map[string]string{
		"imp1":  "SELF/dir/s1.css",
		"bg1":   "SELF/dir/s1.css",
		"font1": "SELF/dir/s1.css",
		"imp2":  "-",
		"bg2":   "-",
		"font2": "-",
	})
}

// TestSecGap1SameOriginFrameLocationIncumbent verifies FETCH-01:
// assigning frames[0].location = url (or .location.href / .assign) on a
// same-origin about:blank iframe uses the calling document as source and
// Referer, not the target about:blank document.
func TestSecGap1SameOriginFrameLocationIncumbent(t *testing.T) {
	t.Parallel()
	s := newRefServer(t, map[string]refPage{
		"/parent": {body: `<!doctype html><iframe id=f1></iframe><iframe id=f2></iframe>
			<script>
				document.getElementById('f1').contentWindow.location = '/child?k=loc';
				document.getElementById('f2').contentWindow.location.href = '/child?k=href';
			</script>`},
		"/child": {body: `<!doctype html><p>ok</p>`},
	})
	tp := newWebPage(t)
	tp.load(s.URL + "/parent")
	tp.waitRef(s, "loc", "href")
	s.expect(t, map[string]string{
		"loc":  "SELF/parent",
		"href": "SELF/parent",
	})
}

// TestSecGap1ModuleAndSrcdocReferrer verifies FETCH-01:
//   - a static module import uses the importing module's URL as Referer;
//   - script fetches from an about:srcdoc document use its container's URL.
func TestSecGap1ModuleAndSrcdocReferrer(t *testing.T) {
	t.Parallel()
	s := newRefServer(t, map[string]refPage{
		"/page": {body: `<!doctype html>
			<script type="module" src="/mod/entry.js?k=entry"></script>
			<iframe srcdoc='<script type="module" src="/srcdoc.js?k=srcdoc"></script>'></iframe>`},
		"/mod/entry.js": {body: `import { v } from "./dep.js?k=dep"; console.log("mod:" + v);`},
		"/mod/dep.js":   {body: `export const v = 42;`},
		"/srcdoc.js":    {body: `console.log("srcdoc:ok");`},
	})
	tp := newWebPage(t)
	tp.load(s.URL + "/page")
	tp.waitRef(s, "entry", "dep", "srcdoc")
	s.expect(t, map[string]string{
		"entry":  "SELF/page",
		"dep":    "SELF/mod/entry.js?k=entry",
		"srcdoc": "SELF/page",
	})
}

// TestSecGap1EngineCORPRedirectHop verifies FETCH-03 in the engine:
// CORP/COEP is enforced on cross-origin redirect responses for images
// and frames before following the redirect to a same-origin target.
func TestSecGap1EngineCORPRedirectHop(t *testing.T) {
	t.Parallel()
	var blockedImgHits, okImgHits, blockedFrameHits atomic.Int32
	var srvA, srvB *httptest.Server
	srvA = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/page":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, `<!doctype html>
				<img src="%s/redir-so" onload="console.log('img-so:load')" onerror="console.log('img-so:error')">
				<img src="%s/redir-ok" onload="console.log('img-ok:load')" onerror="console.log('img-ok:error')">`, srvB.URL, srvB.URL)
		case "/iso":
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
			w.Header().Set("Cross-Origin-Embedder-Policy", "require-corp")
			fmt.Fprintf(w, `<!doctype html><iframe src="%s/frame-redir"></iframe>`, srvB.URL)
		case "/target-blocked.png":
			blockedImgHits.Add(1)
			w.Header().Set("Content-Type", "image/gif")
			w.Write([]byte("GIF89a\x01\x00\x01\x00\x80\x00\x00\x00\x00\x00\xff\xff\xff!\xf9\x04\x01\x00\x00\x00\x00,\x00\x00\x00\x00\x01\x00\x01\x00\x00\x02\x02D\x01\x00;"))
		case "/target-ok.png":
			okImgHits.Add(1)
			w.Header().Set("Content-Type", "image/gif")
			w.Write([]byte("GIF89a\x01\x00\x01\x00\x80\x00\x00\x00\x00\x00\xff\xff\xff!\xf9\x04\x01\x00\x00\x00\x00,\x00\x00\x00\x00\x01\x00\x01\x00\x00\x02\x02D\x01\x00;"))
		case "/frame-target":
			blockedFrameHits.Add(1)
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("Cross-Origin-Embedder-Policy", "require-corp")
			w.Write([]byte(`<script>console.log('frame:REACHED')</script>`))
		}
	}))
	defer srvA.Close()
	srvB = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redir-so":
			w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
			http.Redirect(w, r, srvA.URL+"/target-blocked.png", http.StatusFound)
		case "/redir-ok":
			w.Header().Set("Cross-Origin-Resource-Policy", "cross-origin")
			http.Redirect(w, r, srvA.URL+"/target-ok.png", http.StatusFound)
		case "/frame-redir":
			// No CORP header under parent COEP: require-corp.
			http.Redirect(w, r, srvA.URL+"/frame-target", http.StatusFound)
		}
	}))
	defer srvB.Close()

	tp := newWebPage(t)
	tp.load(srvA.URL + "/page")
	if !reWait(tp, "img-so:error") || !reWait(tp, "img-ok:load") {
		t.Fatalf("unexpected image outcomes; logs=%q", tp.logs.get(""))
	}
	if blockedImgHits.Load() != 0 {
		t.Errorf("CORP-blocked image redirect still contacted target (%d hits)", blockedImgHits.Load())
	}
	if okImgHits.Load() != 1 {
		t.Errorf("control image redirect did not contact target (%d hits)", okImgHits.Load())
	}

	tp2 := newWebPage(t)
	tp2.load(srvA.URL + "/iso")
	reSettle(tp2)
	if blockedFrameHits.Load() != 0 {
		t.Errorf("COEP-blocked frame redirect still contacted target (%d hits)", blockedFrameHits.Load())
	}
}

// TestSecGap1SecureContextNestedFrames verifies NET-02 across nested
// frame types (srcdoc, about:blank, blob:, sandboxed) under both
// potentially trustworthy (localhost) and untrustworthy (http://insecure.test)
// parents.
func TestSecGap1SecureContextNestedFrames(t *testing.T) {
	t.Parallel()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/top":
			tag := r.URL.Query().Get("t")
			fmt.Fprintf(w, `<!doctype html>
				<iframe srcdoc='<script>console.log("%s:srcdoc:" + isSecureContext + ":" + typeof navigator.registerProtocolHandler)</script>'></iframe>
				<iframe sandbox="allow-scripts" srcdoc='<script>console.log("%s:sbsdoc:" + isSecureContext)</script>'></iframe>
				<iframe id=bf></iframe>
				<script>
					var u = URL.createObjectURL(new Blob(['<script>console.log("%s:blob:" + isSecureContext)<\/script>'], {type: 'text/html'}));
					document.getElementById('bf').src = u;
				</script>`, tag, tag, tag)
		}
	}))
	defer srv.Close()
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	cl := multiHostClient(t, srv.Listener.Addr().String())
	prof := profile.OpenInMemory()
	defer prof.Close()

	// Trustworthy parent: srcdoc, sandboxed srcdoc, and blob: child are all secure contexts.
	tpSec := newWebPage(t, withProfile(prof), func(c *Config) { c.Loader = probeLoader(t, prof, cl) })
	tpSec.load("http://localhost:" + port + "/top?t=SEC")
	for _, want := range []string{"SEC:srcdoc:true:function", "SEC:sbsdoc:true", "SEC:blob:true"} {
		if !reWait(tpSec, want) {
			t.Errorf("secure parent missing %q; logs=%q", want, tpSec.logs.get(""))
		}
	}

	// Untrustworthy parent: none of srcdoc, sandboxed srcdoc, or blob: may be a secure context.
	tpInsec := newWebPage(t, withProfile(prof), func(c *Config) { c.Loader = probeLoader(t, prof, cl) })
	tpInsec.load("http://insecure.test:" + port + "/top?t=INSEC")
	for _, want := range []string{"INSEC:srcdoc:false:undefined", "INSEC:sbsdoc:false", "INSEC:blob:false"} {
		if !reWait(tpInsec, want) {
			t.Errorf("insecure parent missing %q; logs=%q", want, tpInsec.logs.get(""))
		}
	}
}

// TestSecGap1ClearDataInvalidatesBFCache verifies STATE-03 and STATE-05:
// a Clear-Site-Data response header clears cookies/storage and evicts
// cached BFCache documents so Back re-fetches instead of restoring stale
// pre-clear state.
func TestSecGap1ClearDataInvalidatesBFCache(t *testing.T) {
	t.Parallel()
	var aHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/a":
			n := aHits.Add(1)
			http.SetCookie(w, &http.Cookie{Name: "s", Value: "1", Path: "/"})
			fmt.Fprintf(w, `<!doctype html><script>localStorage.setItem("k","v"); console.log("a-load:" + %d)</script><a id=go href="/b">b</a>`, n)
		case "/b":
			w.Header().Set("Clear-Site-Data", `"cookies", "storage"`)
			fmt.Fprint(w, `<!doctype html><script>console.log("b-done:" + document.cookie + "|" + localStorage.getItem("k"))</script>`)
		}
	}))
	defer srv.Close()

	prof := profile.OpenInMemory()
	defer prof.Close()
	tp := newWebPage(t, withProfile(prof))
	tp.load(srv.URL + "/a")
	if !reWait(tp, "a-load:1") {
		t.Fatalf("a did not load: %q", tp.logs.get(""))
	}
	tp.click("go")
	if !reWait(tp, "b-done:|null") {
		t.Fatalf("Clear-Site-Data did not clear cookies/localStorage before /b ran: %q", tp.logs.get(""))
	}
	// Back must NOT restore /a from BFCache: it must re-fetch /a (a-load:2).
	tp.Back()
	if !reWait(tp, "a-load:2") {
		t.Errorf("Clear-Site-Data did not evict BFCache entry; logs=%q, aHits=%d", tp.logs.get(""), aHits.Load())
	}
}
