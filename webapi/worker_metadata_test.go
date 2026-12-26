package webapi_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"browser/netload"
	"browser/webapi"
	"browser/webapi/webapitest"
)

func TestWorkerAndSWFetchMetadataHeaders(t *testing.T) {
	var mu sync.Mutex
	seen := map[string][2]string{} // path -> [dest, mode]
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen[r.URL.Path] = [2]string{r.Header.Get("Sec-Fetch-Dest"), r.Header.Get("Sec-Fetch-Mode")}
		mu.Unlock()
		w.Header().Set("Content-Type", "text/javascript")
		switch r.URL.Path {
		case "/module.js":
			w.Write([]byte(`import "/dep.js"; postMessage("ok")`))
		case "/dep.js", "/import.js":
			w.Write([]byte(`// dependency`))
		case "/worker.js":
			w.Write([]byte(`importScripts("/import.js");postMessage("ok");`))
		case "/sw.js":
			w.Write([]byte(`self.addEventListener("install", () => {});`))
		case "/worklet.js":
			w.Write([]byte(`registerProcessor("p", class extends AudioWorkletProcessor { process() { return false; } });`))
		default:
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte("<!doctype html><body></body>"))
		}
	}))
	t.Cleanup(srv.Close)

	ld := netload.NewLoader()
	ld.AllowPrivateNetwork = true
	reg := webapi.NewSWRegistry(webapi.SWConfig{Loader: ld, Fonts: webapitest.Fonts()})
	t.Cleanup(reg.Close)
	u, _ := url.Parse(srv.URL + "/page.html")
	key := webapi.SWKey{TopSite: "http://127.0.0.1", Origin: "http://" + u.Host}
	cli := reg.NewClient(webapi.SWClientInit{Key: key, URL: u, Secure: true})
	e := webapitest.New(t, "<!doctype html><body></body>", webapitest.Options{
		URL:    u.String(),
		Loader: ld,
		Window: webapi.Options{MaxWorkers: 4, ServiceWorkers: reg, ServiceWorkerClient: cli},
	})
	t.Cleanup(e.W.Close)

	e.Run(`var done = false, errs = [];
	  (async () => {
	    for (const module of [false,true]) await new Promise((res, rej) => {
	      const w = module ? new Worker("/module.js",{type:"module"}) : new Worker("/worker.js");
	      w.onmessage = () => { w.terminate(); res(); };
	      w.onerror = () => rej("worker error");
	    });
	    await navigator.serviceWorker.register("/sw.js");
	    const ctx = new OfflineAudioContext(1, 128, 44100);
	    await ctx.audioWorklet.addModule("/worklet.js");
	  })().catch(err => errs.push(String(err))).finally(() => { done = true; });`)
	if !e.WaitJS(10*time.Second, "done") {
		t.Fatalf("timeout; errs=%s console=%s", e.String("errs.join(',')"), e.ConsoleText())
	}
	if errs := e.String("errs.join(',')"); errs != "" {
		t.Fatalf("unexpected errors: %s", errs)
	}

	mu.Lock()
	defer mu.Unlock()
	for path, want := range map[string][2]string{
		"/module.js":  {"worker", "same-origin"},
		"/dep.js":     {"worker", "cors"},
		"/import.js":  {"script", "no-cors"},
		"/worker.js":  {"worker", "same-origin"},
		"/sw.js":      {"serviceworker", "same-origin"},
		"/worklet.js": {"audioworklet", "cors"},
	} {
		if got := seen[path]; got != want {
			t.Errorf("%s: got (Sec-Fetch-Dest=%q, Sec-Fetch-Mode=%q), want (%q, %q)", path, got[0], got[1], want[0], want[1])
		}
	}
}
