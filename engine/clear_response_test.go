package engine

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"browser/profile"
)

func TestClearResponseLiveWriter(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/writer":
			if hits.Add(1) == 1 {
				fmt.Fprint(w, `<script>
  var worker = new Worker("/heartbeat.js");
  worker.onmessage = function(){
    localStorage.setItem("key","old");
    if (!window.wrote) { window.wrote=true; console.log("writing") }
  };
  setInterval(function(){ localStorage.setItem("key","old") },10)
  </script>`)
			} else {
				fmt.Fprint(w, `<script>console.log("reloaded:"+localStorage.getItem("key"))</script>`)
			}
		case "/heartbeat.js":
			w.Header().Set("Content-Type", "text/javascript")
			fmt.Fprint(w, `setInterval(function(){postMessage("tick")},10)`)
		case "/clear":
			w.Header().Set("Clear-Site-Data", `"executionContexts", "storage"`)
			fmt.Fprint(w, "<body>done")
		}
	}))
	defer srv.Close()
	p := profile.OpenInMemory()
	t.Cleanup(func() { p.Close() })
	writer := newWebPage(t, withProfile(p))
	reader := newWebPage(t, withProfile(p))
	writer.Navigate(srv.URL + "/writer")
	if !reWait(writer, "writing") {
		t.Fatal("writer failed to start")
	}
	reader.load(srv.URL + "/clear")
	if !reWait(writer, "reloaded:null") {
		t.Errorf("writer did not reload with empty storage: %v", writer.logs.get(""))
	}
	time.Sleep(100 * time.Millisecond) // allow several ticks of the old timer
	if v := secGapEval(reader, `localStorage.getItem("key")`); v != "null" {
		t.Errorf("writer restored %q", v)
	}
}

func TestClearResponseBFCacheScope(t *testing.T) {
	p, q := profile.OpenInMemory(), profile.OpenInMemory()
	t.Cleanup(func() { p.Close(); q.Close() })
	srv := newBFServer(t, bfPages(""))
	clear := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/clear" {
			w.Header().Set("Clear-Site-Data", `"storage"`)
		}
		fmt.Fprint(w, "<!doctype html><body>ok")
	}))
	defer clear.Close()
	for _, tc := range []struct {
		name, url string
		prof      *profile.Profile
	}{{"other origin", srv.URL, p}, {"other profile", clear.URL, q}} {
		t.Run(tc.name, func(t *testing.T) {
			tab := newWebPage(t, withProfile(tc.prof))
			tab.load(tc.url + "/a")
			tab.load(tc.url + "/b")
			if bfLen(tab) == 0 {
				t.Fatal("no frozen entry")
			}
			newWebPage(t, withProfile(p)).load(clear.URL + "/clear")
			tab.goBackTo("/a")
			if why := evalJS(tab, `performance.getEntriesByType("navigation")[0].type`); why != `"navigate"` {
				t.Errorf("unrelated page evicted: %s", why)
			}
		})
	}
}
