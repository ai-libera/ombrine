package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"browser/dom"
	"browser/js"
	"browser/netload"
)

func TestInspectResponseFormat(t *testing.T) {
	t.Parallel()
	s := inspectNetworkState{}
	const original = `{"nested":[{"k":"{\\\"a:,}"}],"k":9007199254740993,"k":-1.20e-3}`
	body := InspectResponse{Text: original}
	v := s.response(body, "application/problem+JSON; charset=utf-8")
	if !v.JSON || v.Raw || !strings.Contains(v.Text, "\n  \"nested\": [") ||
		!strings.Contains(v.Text, `"k": 9007199254740993`) || !strings.Contains(v.Text, `"k": -1.20e-3`) {
		t.Fatalf("formatted JSON lost structure, precision or duplicate keys: %+v", v)
	}
	s.raw = true
	if raw := s.response(body, "application/json"); !raw.JSON || !raw.Raw || raw.Text != original {
		t.Errorf("raw: %+v", raw)
	}
	for _, tc := range []struct {
		v    InspectResponse
		note string
	}{
		{InspectResponse{Expired: true, Text: "stale"}, "no longer"},
		{InspectResponse{Incomplete: true, Text: "partial"}, "not received"},
		{InspectResponse{Binary: true, Text: "bytes"}, "UTF-8"},
		{InspectResponse{Text: "\x00"}, "UTF-8"},
		{InspectResponse{Text: "\xff"}, "UTF-8"},
		{InspectResponse{}, "empty"},
	} {
		if got := s.response(tc.v, "text/plain"); got.Text != "" || !strings.Contains(got.Note, tc.note) {
			t.Errorf("%+v => %+v", tc, got)
		}
	}
	s.raw = false
	for _, input := range []string{
		`{"a":`,
		strings.Repeat("[", 2000) + strings.Repeat("]", 2000),
		"[" + strings.Repeat("1,", 80000) + "1]",
	} {
		got := s.response(InspectResponse{Text: input}, "application/json")
		if got.JSON || got.Note == "" || !strings.HasPrefix(input, got.Text) || len(got.Text) > inspectBodyPage {
			t.Errorf("missing bounded fallback for %d bytes", len(input))
		}
	}
	got := s.response(InspectResponse{Text: "a\u202eb\u202c\x1bc\r\nd\xe2\x82", Truncated: true}, "application/json")
	if got.Text != "abc\nd" || got.JSON || !strings.Contains(got.Note, "Truncated") || !strings.Contains(got.Note, "Control") {
		t.Errorf("prefix not cleaned: %+v", got)
	}
	originalPages := strings.Repeat("€", inspectBodyPage) + strings.Repeat("\n", inspectBodyLines*3+1) + "end"
	var b strings.Builder
	for i := 0; i < 10; i++ {
		s.page = i
		page := s.response(InspectResponse{Text: originalPages}, "text/plain")
		if !utf8.ValidString(page.Text) || len(page.Text) > inspectBodyPage || strings.Count(page.Text, "\n") > inspectBodyLines ||
			page.Page != i+1 || page.Pages < 5 {
			t.Fatalf("bad page %d/%d of %d bytes", page.Page, page.Pages, len(page.Text))
		}
		b.WriteString(page.Text)
		if page.Page == page.Pages {
			break
		}
	}
	if b.String() != originalPages {
		t.Error("paging lost or duplicated text")
	}
}

type inspectBodyTab struct {
	*fakeInspect
	bodies map[int64]string
}

func (f *inspectBodyTab) InspectTab(id string) InspectTarget {
	if id == "net" {
		return f
	}
	return nil
}

func (f *inspectBodyTab) InspectResponse(id int64, scope InspectNetworkScope) (InspectResponse, bool) {
	r, ok := f.Request(id)
	if !ok || !scope.Allows(f.Page(), r.Source) {
		return InspectResponse{}, false
	}
	return InspectResponse{Text: f.bodies[id]}, true
}

func TestInspectNetworkViews(t *testing.T) {
	const payload = `{"a":"</code></pre><img src=x><script>window.flag=1</script>","k":42}`
	pages := "page-one" + strings.Repeat("\n", inspectBodyLines) + "page-two" + strings.Repeat("\n", inspectBodyLines) + "page-three"
	f := &inspectBodyTab{fakeInspect: &fakeInspect{}, bodies: map[int64]string{1: payload, 3: pages}}
	config := func(c *Config) { c.Inspect = f }
	srv := newServer(t, map[string]string{"/p": "<title>Record</title>"})
	target := newWebPage(t, config)
	target.load(srv.URL + "/p")
	f.page = target.Page
	var snap inspectSnap
	target.do(func(d *Doc) { snap = inspectTake(d, "", false) })
	snap.Answered = true
	r := InspectRequest{ID: 1, Start: time.Now(), Duration: 14 * time.Millisecond, Done: true, Status: 200, Method: "GET", Dest: "fetch",
		URL: srv.URL + "/v1/private-token", Source: snap.network.source, MIME: "application/json",
		RespHeaders: http.Header{"X-Private": {"header-token"}},
		Timing:      &InspectTiming{Request: 2 * time.Millisecond, FirstByte: 6 * time.Millisecond}}
	script := r
	script.ID, script.URL, script.Dest, script.MIME = 3, srv.URL+"/bundle.js", "script", "application/javascript"
	f.reqs = []InspectRequest{r, {ID: 2, Start: r.Start, Done: true, URL: "https://other.invalid/fetch", Dest: "fetch", Status: 200}, script}
	tp := newTestPage(t, false, config)
	tp.load("about:inspect?tab=net&view=network&type=fetch&req=1&op=netdetail&cmd=response&request=1")
	waitText(t, tp, "network actions", "Copy timing HAR")
	if text := docText(tp); strings.Contains(text, "window.flag") || !strings.Contains(text, "header-token") {
		t.Fatal("headers must be the initial view")
	}
	cmd := func(c string) { ipAct(tp, formWith("op", "netdetail"), nil, "cmd="+c) }
	cmd("response")
	waitText(t, tp, "formatted response", `"k": 42`)
	if hasElement(tp, func(n *dom.Node) bool { return n.IsHTMLElement("script") || n.IsHTMLElement("img") }) {
		t.Fatal("response created an element")
	}
	if text := docText(tp); !strings.Contains(text, "<img src=x>") || strings.Contains(text, "header-token") {
		t.Fatal("incorrect response preview")
	}
	cmd("raw")
	waitText(t, tp, "original response", payload)
	if strings.Contains(tp.url(), "raw") || strings.Contains(tp.url(), "window.flag") {
		t.Fatalf("ephemeral state in URL: %q", tp.url())
	}
	cmd("timing")
	waitText(t, tp, "measured phases", "Request to first byte")
	if text := docText(tp); !strings.Contains(text, "4.00 ms") || !strings.Contains(text, "8.00 ms") {
		t.Error("missing phase durations")
	}
	cmd("headers")
	waitText(t, tp, "back to headers", "header-token")
	ipAct(tp, formWith("op", "nethar"), nil, "")
	tp.waitFor("copied timing log", func(d *Doc) bool { return strings.Contains(toastTextIn(d), "Copied timing HAR") })
	pageClipboard.Lock()
	clip := pageClipboard.text
	pageClipboard.Unlock()
	if !json.Valid([]byte(clip)) || !strings.Contains(clip, "https://example.invalid/request-1") ||
		strings.Contains(clip, "request-2") || strings.Contains(clip, "token") || strings.Contains(clip, "window.flag") || strings.Contains(clip, srv.URL) {
		t.Fatalf("HAR: %q", clip)
	}
	ipAct(tp, formWith("op", "req"), nil, "req=2")
	cmd("response")
	waitText(t, tp, "cross-origin response", "Only same-origin responses")
	if strings.Contains(docText(tp), "window.flag") {
		t.Fatal("body leaked across selection")
	}
	ipChange(tp, formWith("op", "filter"), "type", "")
	ipAct(tp, formWith("op", "req"), nil, "req=3")
	cmd("response")
	waitText(t, tp, "first body page", "page-one")
	cmd("next")
	waitText(t, tp, "next body page", "page-two")
	cmd("previous")
	waitText(t, tp, "previous body page", "page-one")
	ipAct(tp, formWith("cmd", "seek"), map[string]string{"bodypage": "3"}, "")
	waitText(t, tp, "jump to body page", "page-three")
	if strings.Contains(tp.url(), "bodypage") || strings.Contains(docText(tp), "page-one") {
		t.Fatal("paging retained prior body text or a view parameter")
	}

	// A paused target uses its immutable snapshot. The controls must not
	// run tasks on that target, or carry over after a document change.
	st := &inspectDoc{snap: snap, document: 10, pause: &js.DebugStep{}}
	view := url.Values{"view": {"network"}, "req": {"1"}}
	act := func(id, doc string) {
		q := cloneValues(view)
		q.Set("op", "netdetail")
		q.Set("cmd", "response")
		q.Set("request", id)
		q.Set("document", doc)
		tp.Page.inspectAction(st, f, q, &ipCtx{View: view})
	}
	act("2", "10")
	act("1", "9")
	if st.network.panel != "" {
		t.Fatal("stale or mismatched response control accepted")
	}
	act("1", "10")
	if st.network.panel != "response" {
		t.Fatal("network panel inaccessible while paused")
	}
	target.load(srv.URL + "/p")
	st.network = inspectNetworkState{}
	act("1", "10")
	if st.network.panel != "" || snap.network.current(target.Page) {
		t.Fatal("old document retained access after reload")
	}
}

func TestInspectNetworkScope(t *testing.T) {
	t.Parallel()
	srv := newServer(t, map[string]string{"/p": "<title>Origin</title>"})
	target := newWebPage(t, func(c *Config) { c.Inspect = fakeInspectHost{} })
	target.load(srv.URL + "/p")
	u, _ := url.Parse(srv.URL + "/data")
	other, _ := url.Parse("https://elsewhere.invalid/data")
	target.do(func(d *Doc) {
		ds := d.ds
		scope := inspectNetworkScope(ds)
		resp := &netload.Response{URL: u}
		for _, tc := range []struct {
			name    string
			req     netload.Request
			r       *netload.Response
			allowed bool
		}{
			{"same origin", netload.Request{URL: u}, resp, true},
			{"redirect", netload.Request{URL: u}, &netload.Response{URL: u, Redirected: true, URLList: []*url.URL{u, u}}, true},
			{"crossed origin", netload.Request{URL: u}, &netload.Response{URL: u, Redirected: true, URLList: []*url.URL{u, other, u}}, false},
			{"missing hop", netload.Request{URL: u}, &netload.Response{URL: u, Redirected: true}, false},
			{"final origin", netload.Request{URL: u}, &netload.Response{URL: other}, false},
			{"initial origin", netload.Request{URL: other}, resp, false},
			{"initiator", netload.Request{URL: u, Initiator: other}, resp, false},
			{"another navigation", netload.Request{URL: u, Dest: netload.DestDocument}, resp, false},
			{"frame", netload.Request{URL: u, Dest: netload.DestIframe}, resp, false},
			{"download", netload.Request{URL: u, Download: true}, resp, false},
		} {
			source := InspectRequestSource(ds.ctx, &tc.req).Response(tc.r)
			if scope.Allows(target.Page, source) != tc.allowed {
				t.Errorf("wrong scope for %s", tc.name)
			}
		}
		if scope.Allows(new(Page), scope.source) || scope.Allows(nil, scope.source) {
			t.Error("scope transferable across pages")
		}
	})
}

type inspectCallerObserver chan InspectRequest

func (o inspectCallerObserver) ObserveFetch(ctx context.Context, req *netload.Request) (func(*netload.Response, error), error) {
	var id int64
	switch req.URL.Path {
	case "/data":
		id = 1
	case "/xhr":
		id = 2
	case "/p":
		id = 3
	case "/frame-data":
		id = 4
	case "/worker-data":
		id = 5
	case "/upload":
		id = 6
	default:
		return nil, nil
	}
	source := InspectRequestSource(ctx, req)
	return func(resp *netload.Response, err error) {
		o <- InspectRequest{ID: id, URL: req.URL.String(), Done: true, Status: 200, Source: source.Response(resp)}
	}, nil
}

func TestInspectNetworkCaller(t *testing.T) {
	t.Parallel()
	const script = `function press() {
  const xhr=new XMLHttpRequest();
  xhr.open("GET","/xhr");
  const body = new ReadableStream({
    start(c) { c.enqueue(new Uint8Array([65])); c.close(); }
  });

  fetch("/data").then(r => r.text());
  xhr.send();
  fetch("/upload", {method:"POST", duplex:"half", body}).then(r => r.text());
}
press();`
	srv := newServer(t, map[string]string{
		"/p":        `<title>Shop</title><script src="/press.js"></script><script>window.worker=new Worker("/worker.js")</script><iframe src="/frame"></iframe>`,
		"/press.js": script, "/data": "ok", "/xhr": "ok", "/upload": "ok",
		"/frame": `<script>fetch("/frame-data").then(r=>r.text())</script>`, "/frame-data": "frame",
		"/worker.js": `fetch("/worker-data").then(r=>r.text())`, "/worker-data": "worker",
	})
	seen := make(inspectCallerObserver, 8)
	l := netload.NewLoader()
	l.Observer = seen
	f := &inspectBodyTab{fakeInspect: &fakeInspect{}}
	target := newWebPage(t, func(c *Config) { c.Inspect = f; c.Loader = l })
	target.load(srv.URL + "/p")
	f.page = target.Page
	var scope InspectNetworkScope
	target.do(func(d *Doc) { scope = inspectNetworkScope(d.ds) })
	want := js.DebugSourceID(srv.URL+"/press.js", script)
	lines := map[int64]int{1: 8, 2: 9, 6: 10}
	for range 6 {
		select {
		case r := <-seen:
			if r.ID == 4 || r.ID == 5 {
				if scope.Allows(target.Page, r.Source) {
					t.Errorf("a frame or worker inherited the window's inspection scope: %s", r.URL)
				}
				continue
			}
			if !scope.Allows(target.Page, r.Source) {
				t.Fatalf("request %d lost provenance", r.ID)
			}
			c := r.Source.caller
			if line := lines[r.ID]; line != 0 && (c.SourceID != want || c.Line != line || c.Column < 1) {
				t.Fatalf("request %d wrong call site: %+v", r.ID, c)
			}
			f.reqs = append(f.reqs, r)
		case <-time.After(testTimeout):
			t.Fatalf("requests did not finish: %v %v", srv.requests(), target.logs.get(""))
		}
	}
	tp := newTestPage(t, false, func(c *Config) { c.Inspect = f })
	tp.load("about:inspect?tab=net&view=network&req=1")
	waitText(t, tp, "initiating script", "press.js:8:")
	ipAct(tp, formWith("op", "netdetail"), nil, "cmd=source")
	tp.waitFor("selected fetch source line", func(d *Doc) bool {
		st := d.ds.ipage.insp
		return st.source.view != nil && st.source.view.Line == 8
	})
	if !strings.Contains(tp.url(), "view=sources") || strings.Contains(tp.url(), "req=") || strings.Contains(tp.url(), "press.js") {
		t.Fatalf("source view URL: %q", tp.url())
	}
	if requests := strings.Join(srv.requests(), "\n"); strings.Count(requests, "GET /press.js") != 1 || strings.Count(requests, "GET /data") != 1 {
		t.Errorf("inspection repeated requests: %s", requests)
	}
}

func TestInspectNetworkTimingHAR(t *testing.T) {
	t.Parallel()
	target := loadPage(t, "<title>Timeline</title>")
	var scope InspectNetworkScope
	target.do(func(d *Doc) { scope = inspectNetworkScope(d.ds) })
	r := InspectRequest{Source: scope.source, Method: "private-method", Proto: "private-protocol", URL: "https://site.test/private?secret=1",
		Status: 200, StatusText: "private-status", MIME: "text/private", Done: true, Size: 77, Dest: "fetch",
		Start: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Duration: 19 * time.Millisecond,
		Timing:     &InspectTiming{DNS: time.Millisecond, Connect: 4 * time.Millisecond, TLS: 3 * time.Millisecond, Request: 7 * time.Millisecond, FirstByte: 12 * time.Millisecond},
		ReqHeaders: http.Header{"Authorization": {"private-authorization"}}, RespHeaders: http.Header{"Set-Cookie": {"private-cookie"}}}
	rows := []InspectRequest{r}
	for _, modify := range []func(*InspectRequest){
		func(r *InspectRequest) { r.Done = false },
		func(r *InspectRequest) { r.Incomplete = true },
		func(r *InspectRequest) { r.Streaming = true },
		func(r *InspectRequest) { r.Settling = true },
		func(r *InspectRequest) { r.Err = "private-error" },
		func(r *InspectRequest) { r.Blocked = true },
		func(r *InspectRequest) { r.Dest = "image" },
		func(r *InspectRequest) { r.Source = InspectResponseSource{} },
	} {
		copy := r
		modify(&copy)
		rows = append(rows, copy)
	}
	r.Start = r.Start.Add(2 * time.Second)
	r.Method, r.Proto, r.FromCache = "GET", "HTTP/1.1", true
	rows = append(rows, r)
	selected := inspectNetworkRows(&inspectPageData{}, rows, url.Values{"type": {"fetch"}})
	har := inspectTimingHAR(scope, target.Page, selected)
	for _, secret := range []string{"private", "site.test", "secret", "2026", "Authorization", "Set-Cookie"} {
		if strings.Contains(har, secret) {
			t.Errorf("HAR disclosed %q", secret)
		}
	}
	var report struct {
		Log struct {
			Version string
			Entries []struct {
				StartedDateTime string
				Request         struct{ Method string }
				Timings         struct{ Blocked, DNS, Connect, SSL, Send, Wait, Receive float64 }
			}
		}
	}
	if err := json.Unmarshal([]byte(har), &report); err != nil || report.Log.Version != "1.2" || len(report.Log.Entries) != 2 {
		t.Fatalf("HAR %v: %s", err, har)
	}
	a, b := report.Log.Entries[0], report.Log.Entries[1]
	p := a.Timings
	if a.Request.Method != "OTHER" || b.Request.Method != "GET" || b.StartedDateTime != "1970-01-01T00:00:02Z" ||
		p.Blocked != 2 || p.DNS != 1 || p.Connect != 4 || p.SSL != 3 || p.Wait != 5 || p.Receive != 7 || b.Timings.Wait != 19 {
		t.Errorf("incorrect HAR summary: %+v", report)
	}
}
