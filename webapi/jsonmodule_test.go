package webapi_test

// Fetch rules of JSON modules (import with {type: "json"}).

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"browser/netload"
	"browser/webapi/webapitest"
)

type jsonModuleServers struct {
	a, b *httptest.Server
	mu   sync.Mutex
	// reqs are the requests either server got
	reqs map[string][]http.Header
}

func newJSONModuleServers(t *testing.T) *jsonModuleServers {
	t.Helper()
	s := &jsonModuleServers{reqs: map[string][]http.Header{}}
	serve := func(name string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			s.mu.Lock()
			s.reqs[name+r.URL.Path] = append(s.reqs[name+r.URL.Path], r.Header.Clone())
			s.mu.Unlock()
			ct := "application/json"
			body := `{"v": 1}`
			if q := r.URL.Query().Get("type"); q != "" {
				ct = q
			}
			if r.URL.Query().Has("cors") {
				w.Header().Set("Access-Control-Allow-Origin", "*")
			}
			switch r.URL.Path {
			case "/js.js":
				ct, body = "text/javascript", `window.ran = true; export default 2;`
			case "/code":
				body = `window.ran = true`
			case "/bom.json":
				ct, body = "application/json; charset=utf-16", "\xef\xbb\xbf\"\xc3\xa9\""
			case "/root.js":
				ct, body = "text/javascript", `import d from './dep.json' with {type: 'json'}; export default d.v;`
			case "/redir":
				http.Redirect(w, r, s.b.URL+"/x.json?cors", http.StatusFound)
				return
			}
			w.Header().Set("Content-Type", ct)
			w.Header().Set("X-Content-Type-Options", "nosniff")
			fmt.Fprint(w, body)
		}
	}
	s.a = httptest.NewServer(serve("a"))
	s.b = httptest.NewServer(serve("b"))
	t.Cleanup(s.a.Close)
	t.Cleanup(s.b.Close)
	return s
}

func (s *jsonModuleServers) requests(key string) []http.Header {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reqs[key]
}

// jsonImports settles every import of exprs and returns "value" or
// "error name" per entry.
func jsonImports(t *testing.T, e *webapitest.Env, specs []string) []string {
	t.Helper()
	var sb strings.Builder
	sb.WriteString("var out = [], n = 0;\n")
	for i, spec := range specs {
		opts := ", {with: {type: 'json'}}"
		if s, plain := strings.CutPrefix(spec, "js:"); plain {
			spec, opts = s, ""
		}
		fmt.Fprintf(&sb, "import(%q%s).then(function(m){ out[%d] = JSON.stringify(m.default); n++ }, function(e){ out[%d] = e.name; n++ });\n", spec, opts, i, i)
	}
	e.Run(sb.String())
	if !e.WaitJS(10*time.Second, fmt.Sprintf("n == %d", len(specs))) {
		t.Fatalf("imports did not settle: %s", e.ConsoleText())
	}
	out := make([]string, len(specs))
	for i := range out {
		out[i] = e.String(fmt.Sprintf("out[%d]", i))
	}
	return out
}

func checkJSONImports(t *testing.T, e *webapitest.Env, cases [][2]string) {
	t.Helper()
	var specs []string
	for _, c := range cases {
		specs = append(specs, c[0])
	}
	for i, got := range jsonImports(t, e, specs) {
		if got != cases[i][1] {
			t.Errorf("import of %s: %s, want %s\n%s", cases[i][0], got, cases[i][1], e.ConsoleText())
		}
	}
}

func TestJSONModuleMIMEType(t *testing.T) {
	s := newJSONModuleServers(t)
	e := webapitest.New(t, `<!doctype html><body></body>`, webapitest.Options{URL: s.a.URL + "/", Loader: netload.NewLoader()})
	blob := func(typ string) string {
		return e.String(fmt.Sprintf(`URL.createObjectURL(new Blob(['{"v":3}'], {type: %q}))`, typ))
	}
	checkJSONImports(t, e, [][2]string{
		{"/x.json", `{"v":1}`},
		{"/t?type=text/json", `{"v":1}`},
		{"/s?type=application/ld%2Bjson;charset=x", `{"v":1}`},
		{"/h?type=text/html", "TypeError"},
		{"/p?type=text/plain", "TypeError"},
		{"/w?type=application/%20json", "TypeError"}, // not a MIME type
		{"/js.js", "TypeError"},                      // JavaScript is not JSON
		{"js:/x.json", "TypeError"},                  // and JSON needs the attribute
		{"js:/y?type=application/ld%2Bjson", "TypeError"},
		{"/code", "SyntaxError"},
		{"/bom.json", `"é"`},
		{blob("application/json"), `{"v":3}`},
		{blob("text/javascript"), "TypeError"},
		{"js:" + blob("application/json"), "TypeError"},
		{`data:application/json,[4]`, `[4]`},
		{`data:text/javascript,[4]`, "TypeError"},
	})
	e.Expect(`String(window.ran)`, "undefined")
}

func TestJSONModuleRequest(t *testing.T) {
	s := newJSONModuleServers(t)
	ld := netload.NewLoader()
	ld.AllowPrivateNetwork = true
	bu, _ := url.Parse(s.b.URL + "/")
	ld.Jar.SetCookies(bu, []*http.Cookie{{Name: "secret", Value: "1", Path: "/"}})
	e := webapitest.New(t, `<!doctype html><body></body>`, webapitest.Options{URL: s.a.URL + "/page", Loader: ld})
	checkJSONImports(t, e, [][2]string{
		{s.b.URL + "/nocors.json", "TypeError"},
		{s.b.URL + "/cors.json?cors", `{"v":1}`},
		{"/redir", `{"v":1}`},
	})
	got := jsonImports(t, e, []string{"js:/root.js"})
	if got[0] != "1" {
		t.Errorf("static JSON import: %s\n%s", got[0], e.ConsoleText())
	}
	for _, key := range []string{"b/cors.json", "a/dep.json"} {
		rs := s.requests(key)
		if len(rs) != 1 {
			t.Fatalf("%s: %d requests", key, len(rs))
		}
		h := rs[0]
		if d, m, a := h.Get("Sec-Fetch-Dest"), h.Get("Sec-Fetch-Mode"), h.Get("Accept"); d != "json" || m != "cors" || a != "application/json,*/*;q=0.5" {
			t.Errorf("%s: dest %q mode %q accept %q", key, d, m, a)
		}
		// "same-origin" credentials, as for a JavaScript module
		if key == "b/cors.json" && h.Get("Cookie") != "" {
			t.Errorf("%s: cookies sent: %q", key, h.Get("Cookie"))
		}
	}
	if r := s.requests("a/dep.json")[0].Get("Referer"); r != s.a.URL+"/root.js" {
		t.Errorf("referrer %q", r)
	}
}

// A module worker's static JSON import takes the same path.
func TestJSONModuleWorker(t *testing.T) {
	s := newJSONModuleServers(t)
	e := webapitest.New(t, `<!doctype html><body></body>`, webapitest.Options{URL: s.a.URL + "/", Loader: netload.NewLoader()})
	defer e.W.Close()
	e.Run(`var got; var w = new Worker(URL.createObjectURL(new Blob(
		['import d from "` + s.a.URL + `/x.json?cors" with {type: "json"}; postMessage(d.v)'], {type: "text/javascript"})), {type: "module"});
		w.onmessage = function(e) { got = e.data }; w.onerror = function() { got = "error" };`)
	if !e.WaitJS(10*time.Second, `got !== undefined`) {
		t.Fatalf("no message: %s", e.ConsoleText())
	}
	e.Expect(`String(got)`, "1")
}

// A JSON module is a connect-src request (CSP: destination "json"), on
// every redirect hop too; script-src does not govern it.
func TestJSONModuleCSP(t *testing.T) {
	for _, tc := range []struct{ policy, same, cross, redir string }{
		{"connect-src 'none'", "TypeError", "TypeError", "TypeError"},
		{"connect-src 'self'", `{"v":1}`, "TypeError", "TypeError"},
		{"script-src 'none'; connect-src *", `{"v":1}`, `{"v":1}`, `{"v":1}`},
		{"default-src 'none'", "TypeError", "TypeError", "TypeError"},
	} {
		t.Run(tc.policy, func(t *testing.T) {
			s := newJSONModuleServers(t)
			e := cspEnv(t, s.a.URL+"/", tc.policy, "", "<!doctype html><body></body>")
			checkJSONImports(t, e, [][2]string{
				{"/x.json", tc.same},
				{s.b.URL + "/c.json?cors", tc.cross},
				{"/redir", tc.redir},
			})
			if tc.cross == "TypeError" {
				if n := len(s.requests("b/c.json")) + len(s.requests("b/x.json")); n != 0 {
					t.Errorf("%d blocked requests reached the other origin", n)
				}
			}
		})
	}
}

// The import map's integrity metadata applies to JSON modules.
func TestJSONModuleIntegrity(t *testing.T) {
	s := newJSONModuleServers(t)
	sum := sha256.Sum256([]byte(`{"v": 1}`))
	good := "sha256-" + base64.StdEncoding.EncodeToString(sum[:])
	e := webapitest.New(t, `<!doctype html><body></body>`, webapitest.Options{URL: s.a.URL + "/", Loader: netload.NewLoader()})
	u, _ := url.Parse(s.a.URL + "/")
	if err := e.W.AddImportMap(`{"integrity": {"/good.json": "`+good+`", "/bad.json": "sha256-`+strings.Repeat("A", 43)+`="}}`, u); err != nil {
		t.Fatal(err)
	}
	checkJSONImports(t, e, [][2]string{
		{"/good.json", `{"v":1}`},
		{"/bad.json", "TypeError"},
	})
}

// CSS and text modules are not supported yet: in a window an import of one
// fails like a failed fetch, for a static graph too, and never runs the
// response. Unknown types are refused outright.
func TestUnsupportedModuleTypes(t *testing.T) {
	s := newJSONModuleServers(t)
	e := webapitest.New(t, `<!doctype html><body></body>`, webapitest.Options{URL: s.a.URL + "/", Loader: netload.NewLoader()})
	for _, typ := range []string{"css", "text", "yaml"} {
		e.Run(fmt.Sprintf(`var got = ""; import("/js.js", {with: {type: %q}}).then(function(){ got = "loaded" }, function(e){ got = e.name + " " + e.message });`, typ))
		if !e.WaitJS(10*time.Second, `got != ""`) {
			t.Fatalf("%s: import() did not settle", typ)
		}
		want := "not supported yet"
		if typ == "yaml" {
			want = "not a supported module type"
		}
		if got := e.String(`got`); !strings.HasPrefix(got, "TypeError ") || !strings.Contains(got, want) {
			t.Errorf("%s: import(): %s", typ, got)
		}
		// the prefetch reports the static graph as failed (the engine then
		// fires error at the script) only for a type that fails as a fetch
		done, ok := false, false
		e.W.PrefetchModuleGraphResult(s.a.URL+"/main.js", `import a from "/js.js" with {type: "`+typ+`"};`,
			func(o bool) { done, ok = true, o })
		deadline := time.Now().Add(10 * time.Second)
		for !done && time.Now().Before(deadline) {
			e.RunTasks()
			time.Sleep(time.Millisecond)
		}
		if !done || ok != (typ == "yaml") {
			t.Errorf("%s: prefetch done %v ok %v", typ, done, ok)
		}
	}
	if n := len(s.requests("a/js.js")); n != 0 {
		t.Errorf("%d requests for the unsupported imports", n)
	}
	e.Expect(`String(window.ran)`, "undefined")
	// the same URL without a type is its own module
	checkJSONImports(t, e, [][2]string{{"js:/js.js", "2"}})
}

// In a worker CSSStyleSheet is not exposed: a css import is refused, with
// the rest of its graph, while a text import fails as a fetch.
func TestWorkerModuleTypes(t *testing.T) {
	for _, tc := range []struct {
		typ, message string
		deps         int
	}{
		{"css", "not a supported module type", 0},
		{"text", "not supported yet", 1},
	} {
		t.Run(tc.typ, func(t *testing.T) {
			s := newJSONModuleServers(t)
			e := webapitest.New(t, `<!doctype html><body></body>`, webapitest.Options{URL: s.a.URL + "/", Loader: netload.NewLoader()})
			defer e.W.Close()
			e.Run(`var got; var w = new Worker(URL.createObjectURL(new Blob(
				['import("` + s.a.URL + `/x?cors", {with: {type: "` + tc.typ + `"}}).catch(function(e) { postMessage(e.name + " " + e.message) })'],
				{type: "text/javascript"})), {type: "module"});
				w.onmessage = function(e) { got = e.data }; w.onerror = function() { got = "error" };
				var failed = false; var w2 = new Worker(URL.createObjectURL(new Blob(
				['import "` + s.a.URL + `/dep.json?cors" with {type: "json"}; import "` + s.a.URL + `/x?cors" with {type: "` + tc.typ + `"};'],
				{type: "text/javascript"})), {type: "module"});
				w2.onerror = function() { failed = true };`)
			if !e.WaitJS(10*time.Second, `got !== undefined && failed`) {
				t.Fatalf("no answer: %s %s", e.String(`String(got) + " " + failed`), e.ConsoleText())
			}
			if got := e.String(`got`); !strings.HasPrefix(got, "TypeError ") || !strings.Contains(got, tc.message) {
				t.Errorf("import(): %s", got)
			}
			if n := len(s.requests("a/x")); n != 0 {
				t.Errorf("%d requests for the %s import", n, tc.typ)
			}
			if n := len(s.requests("a/dep.json")); n != tc.deps {
				t.Errorf("%d requests for the other import, want %d", n, tc.deps)
			}
		})
	}
}

// The graph prefetch keys its sources by URL and type: with one URL imported
// both ways, neither load takes the other's text. The prefetch asks for the
// root's own import of the URL first, the linker for the nested one (depth
// first), so a shared entry would cross the two.
func TestJSONModulePrefetchKeyedByType(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ct, body := "text/javascript", ""
		switch r.URL.Path {
		case "/json-outside.js":
			body = `import a from "./js-inside.js"; import x from "./x" with {type: "json"}; export default [a, x];`
		case "/js-inside.js":
			body = `import x from "./x"; export default x;`
		case "/js-outside.js":
			body = `import a from "./json-inside.js"; import x from "./x"; export default [a, x];`
		case "/json-inside.js":
			body = `import x from "./x" with {type: "json"}; export default x;`
		case "/x":
			if r.Header.Get("Sec-Fetch-Dest") == "json" {
				ct, body = "application/json", `{"v": "json"}`
			} else {
				body = `export default "js";`
			}
		}
		w.Header().Set("Content-Type", ct)
		fmt.Fprint(w, body)
	}))
	defer srv.Close()
	for _, tc := range [][2]string{
		{"/json-outside.js", `["js",{"v":"json"}]`},
		{"/js-outside.js", `[{"v":"json"},"js"]`},
	} {
		t.Run(tc[0], func(t *testing.T) {
			e := webapitest.New(t, `<!doctype html><body></body>`, webapitest.Options{URL: srv.URL + "/", Loader: netload.NewLoader()})
			checkJSONImports(t, e, [][2]string{{"js:" + tc[0], tc[1]}})
		})
	}
}

// A module service worker cannot import JSON: its script resource map holds
// scripts, so a response served as one would be parsed as JSON.
func TestJSONModuleServiceWorkerRefused(t *testing.T) {
	for _, tc := range []struct{ name, script, want string }{
		{"plain import", `import "./typed.json";`, "registered"},
		{"json import", `import d from "./typed.json" with {type: "json"};`, "TypeError"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSWSite(t, tc.script)
			e := s.page(t, "/page.html")
			swRun(t, e, `log.push(await navigator.serviceWorker.register("/sw.js", {type: "module"}).then(() => "registered", e => e.name));`, tc.want)
		})
	}
}

// A report-only policy reports a JSON import under connect-src and lets it
// load.
func TestJSONModuleCSPReportOnly(t *testing.T) {
	s := newJSONModuleServers(t)
	e := cspEnv(t, s.a.URL+"/", "", "connect-src 'none'", "<!doctype html><body></body>")
	e.Run(`var reports = []; document.addEventListener("securitypolicyviolation", function(ev) { reports.push(ev.effectiveDirective + " " + ev.disposition) });`)
	checkJSONImports(t, e, [][2]string{{"/x.json", `{"v":1}`}})
	if !e.WaitJS(5*time.Second, `reports.length > 0`) {
		t.Fatalf("no violation reported: %s", e.ConsoleText())
	}
	e.Expect(`reports.filter(function(r) { return r != "connect-src report" }).join()`, "")
}

// upgrade-insecure-requests applies to module prefetches too: an http:
// import from an http page goes out as https (which the plain HTTP test
// server cannot answer), never over cleartext.
func TestModulePrefetchUpgradeInsecureRequests(t *testing.T) {
	s := newJSONModuleServers(t)
	e := cspEnv(t, s.a.URL+"/", "upgrade-insecure-requests", "", "<!doctype html><body></body>")
	checkJSONImports(t, e, [][2]string{
		{s.a.URL + "/x.json", "TypeError"},
		{"js:" + s.a.URL + "/js.js", "TypeError"},
	})
	if n := len(s.requests("a/x.json")) + len(s.requests("a/js.js")); n != 0 {
		t.Errorf("%d module requests went out over cleartext HTTP", n)
	}
}
