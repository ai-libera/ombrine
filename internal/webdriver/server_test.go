package webdriver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDriver(t *testing.T) {
	d := &driver{host: "127.0.0.1:1234", prefix: "/secret/"}
	defer d.end()
	for _, test := range []struct{ host, path, header string }{{"elsewhere", "/secret/status", ""}, {d.host, "/status", ""}, {d.host, "/secret/status", "Origin"}, {d.host, "/secret/status", "Sec-Fetch-Mode"}} {
		r := httptest.NewRequest("GET", test.path, nil)
		r.Host = test.host
		if test.header != "" {
			r.Header.Set(test.header, "null")
		}
		w := httptest.NewRecorder()
		d.ServeHTTP(w, r)
		if w.Code != 404 {
			t.Fatal("request accepted", test)
		}
	}
	base := ""
	call := func(cmd, body string) any {
		t.Helper()
		method, path, _ := strings.Cut(cmd, " ")
		r := httptest.NewRequest(method, d.prefix+base+path, strings.NewReader(body))
		r.Host = d.host
		w := httptest.NewRecorder()
		d.ServeHTTP(w, r)
		var resp object
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &resp) != nil {
			t.Fatalf("%s: %.400s", cmd, w.Body.String())
		}
		return resp["value"]
	}
	session := call("POST session", `{"capabilities":{"alwaysMatch":{}}}`).(object)
	base = "session/" + session["sessionId"].(string) + "/"
	call("POST timeouts", `{"pageLoad":5000,"script":3000}`)
	handle := call("GET window", "")
	tab := call("POST window/new", "{}").(object)
	call("POST window", fmt.Sprintf(`{"handle":%q}`, tab["handle"]))
	call("POST execute/async", `{"script":"let done=arguments[0]; if(document.readyState==='complete')done();else addEventListener('load',()=>done())","args":[]}`)
	blank := call("POST execute/sync", `{"script":"return document.documentElement","args":[]}`).(object)
	call("POST element/"+blank["element-6066-11e4-a52e-4f735466cecf"].(string)+"/click", "{}")
	call("POST window/rect", `{"width":600,"height":480}`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<!doctype html><title>driver</title><input id="a"><button onclick="window.clicked=true">go</button><script>window.wheels=0;addEventListener("wheel",()=>wheels++)</script>`)
	}))
	defer srv.Close()
	call("POST url", fmt.Sprintf(`{"url":%q}`, srv.URL))
	if got := call("GET title", ""); got != "driver" {
		t.Fatal(got)
	}
	exec := func(script string) any {
		t.Helper()
		return call("POST execute/sync", fmt.Sprintf(`{"script":%q,"args":[]}`, script))
	}
	if got := exec("return navigator.webdriver && innerWidth"); got != float64(600) {
		t.Fatal(got)
	}
	if got := call("POST execute/async", `{"script":"let done=arguments[1];setTimeout(()=>done(arguments[0]+1),10)","args":[41]}`); got != float64(42) {
		t.Fatal(got)
	}
	el := call("POST element", `{"using":"css selector","value":"#a"}`).(object)
	id := el["element-6066-11e4-a52e-4f735466cecf"].(string)
	call("POST element/"+id+"/value", `{"text":"abc"}`)
	button := exec("return document.querySelector('button')").(object)
	call("POST element/"+button["element-6066-11e4-a52e-4f735466cecf"].(string)+"/click", "{}")
	if got := exec("return window.clicked && document.querySelector('input').value"); got != "abc" {
		t.Fatal(got)
	}
	call("POST actions", fmt.Sprintf(`{"actions":[{"id":"m","type":"pointer","actions":[{"type":"pointerMove","origin":{"element-6066-11e4-a52e-4f735466cecf":%q},"x":0,"y":0},{"type":"pointerDown","button":0},{"type":"pointerUp","button":0}]},{"id":"k","type":"key","actions":[{"type":"pause"},{"type":"pause"},{"type":"pause"},{"type":"keyDown","value":"x"},{"type":"keyUp","value":"x"}]},{"id":"w","type":"wheel","actions":[{"type":"scroll","x":10,"y":10,"deltaX":0,"deltaY":50}]}]}`, id))
	if got := exec("return window.wheels && document.querySelector('input').value"); !strings.Contains(fmt.Sprint(got), "x") {
		t.Fatal(got)
	}
	exec("addEventListener('pointerdown', e => window.lastPointer=e.pointerType)")
	call("POST actions", `{"actions":[{"type":"pointer","id":"finger","parameters":{"pointerType":"touch"},"actions":[{"type":"pointerMove","x":20,"y":20},{"type":"pointerDown","button":0},{"type":"pointerUp","button":0}]}]}`)
	if got := exec("return window.lastPointer"); got != "touch" {
		t.Fatal(got)
	}
	call("DELETE actions", "")
	call("POST cookie", `{"cookie":{"name":"a","value":"v","httpOnly":true}}`)
	if got := call("GET cookie/a", "").(object); got["httpOnly"] != true {
		t.Fatal(got)
	}
	call("DELETE cookie/a", "")
	if got := call("GET cookie", "").([]any); len(got) != 0 {
		t.Fatal(got)
	}
	if !strings.HasPrefix(call("GET screenshot", "").(string), "iVBOR") {
		t.Fatal("bad screenshot")
	}
	call("DELETE window", "")
	call("POST window", fmt.Sprintf(`{"handle":%q}`, handle))
	if _, f := d.route(context.Background(), "DELETE", strings.TrimSuffix(base, "/"), nil); f != nil || d.session != nil {
		t.Fatal(f)
	}
}

func TestDriverLimits(t *testing.T) {
	d := &driver{}
	defer d.end()
	ctx := context.Background()
	if _, f := d.route(ctx, "POST", "session", object{"capabilities": object{"alwaysMatch": object{"acceptInsecureCerts": true}}}); f == nil {
		t.Fatal("accepted certificate bypass")
	}
	start := func() {
		_, f := d.route(ctx, "POST", "session", object{"capabilities": object{}})
		if f != nil {
			t.Fatal(f)
		}
	}
	start()
	first := d.session.prof
	s := d.session
	for _, tc := range []struct{ path, body, want string }{
		{"url", `{"url":"file:///local"}`, "invalid argument"},
		{"timeouts", `{"implicit":-1}`, "invalid argument"},
		{"window/rect", `{"height":9999999}`, "invalid argument"},
		{"actions", `{"actions":[{"type":"pointer","id":"m","actions":[{"type":"pointerDown","button":100}]}]}`, "invalid argument"},
		{"execute/sync", `{"script":"let a={};a.a=a;return a","args":[]}`, "javascript error"},
		{"execute/sync", `{"script":"return arguments[0]","args":[{"element-6066-11e4-a52e-4f735466cecf":"wrong-e1"}]}`, "stale element reference"},
		{"execute/async", `{"script":"","args":[]}`, "script timeout"},
	} {
		var b object
		if err := json.Unmarshal([]byte(tc.body), &b); err != nil {
			t.Fatal(err)
		}
		if tc.path == "execute/async" {
			s.timeouts["script"] = 30
		}
		if _, f := s.command(ctx, "POST", tc.path, b); f == nil || f.code != tc.want {
			t.Errorf("%s got %v", tc.path, f)
		}
	}
	d.end()
	start()
	if first == d.session.prof || s.id == d.session.id {
		t.Fatal("session state reused")
	}
}

func TestIndependentMouseSources(t *testing.T) {
	s := newSession()
	defer s.close()
	s.current = s.open(nil)
	ctx := context.Background()
	tab := s.window()
	var b object
	if err := json.Unmarshal([]byte(`{"actions":[
 {"type":"pointer","id":"a","actions":[{"type":"pointerMove","x":100,"y":50}]},
 {"type":"pointer","id":"b","actions":[{"type":"pointerMove","x":30,"y":20}]}
 ]}`), &b); err != nil {
		t.Fatal(err)
	}
	if f := s.actions(ctx, tab, b); f != nil {
		t.Fatal(f)
	}
	if tab.input.mice["a"].x != 100 || tab.input.mice["b"].x != 30 {
		t.Fatal("pointer positions shared")
	}
}

func TestWebDriverCloneResponse(t *testing.T) {
	d := &driver{host: "127.0.0.1:1234", prefix: "/secret/"}
	defer d.end()
	for _, tc := range []struct{ path, header string }{
		{"/secret/status", "Referer"}, {"/secrex/status", ""}, {"/secret", ""}, {"/secretXstatus", ""},
	} {
		r := httptest.NewRequest("GET", tc.path, nil)
		r.Host = d.host
		if tc.header != "" {
			r.Header.Set(tc.header, "")
		}
		w := httptest.NewRecorder()
		d.ServeHTTP(w, r)
		if w.Code != 404 {
			t.Errorf("%v: %d", tc, w.Code)
		}
	}
	d.session = newSession()
	d.session.current = d.session.open(nil)
	for _, tc := range []struct{ mode, script string }{
		{"sync", "return {toJSON(){throw Error()}}"},
		{"sync", "return new Proxy({}, {ownKeys(){throw Error()}})"},
		{"async", "arguments[0]({get x(){throw Error()}})"},
	} {
		r := httptest.NewRequest("POST", d.prefix+"session/"+d.session.id+"/execute/"+tc.mode, strings.NewReader(fmt.Sprintf(`{"script":%q,"args":[]}`, tc.script)))
		r.Host = d.host
		w := httptest.NewRecorder()
		d.ServeHTTP(w, r)
		var resp struct{ Value struct{ Error string } }
		if w.Code != 500 || w.Header().Get("Cache-Control") != "no-cache" || json.Unmarshal(w.Body.Bytes(), &resp) != nil || resp.Value.Error != "javascript error" {
			t.Errorf("%s: %d %.300s", tc.script, w.Code, w.Body.String())
		}
	}
}
