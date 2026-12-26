package webapi_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"browser/netload"
	"browser/webapi"
	"browser/webapi/webapitest"
)

// TestRTCErrorDOMExceptionInheritanceAndClone verifies that RTCError inherits
// name/message/code from DOMException.prototype instead of shadowing them on
// RTCError.prototype, and that structuredClone works on RTCError.
func TestRTCErrorDOMExceptionInheritanceAndClone(t *testing.T) {
	env, _, msg := rtcVnetEnv()
	if msg != "" {
		t.Fatal(msg)
	}
	e := webapitest.New(t, "<body></body>", webapitest.Options{
		URL:      "https://example.test/",
		WrapHost: func(h *webapitest.Host) webapi.Host { return rtcHost{Host: h, env: env} },
	})
	e.W.InstallRTCForTest()

	e.Expect(`Object.getOwnPropertyDescriptor(RTCError.prototype, 'name') === undefined`, "true")
	e.Expect(`Object.getOwnPropertyDescriptor(RTCError.prototype, 'message') === undefined`, "true")
	e.Expect(`Object.getOwnPropertyDescriptor(RTCError.prototype, 'code') === undefined`, "true")
	e.Run(`var err = new RTCError({errorDetail: 'sctp-failure', sctpCauseCode: 7}, 'boom');`)
	e.Expect(`Object.getOwnPropertyDescriptor(DOMException.prototype, 'name').get.call(err)`, "OperationError")
	e.Expect(`Object.getOwnPropertyDescriptor(DOMException.prototype, 'message').get.call(err)`, "boom")
	e.Expect(`Object.getOwnPropertyDescriptor(DOMException.prototype, 'code').get.call(err)`, "0")
	e.Expect(`var cl = structuredClone(err); [cl instanceof DOMException, cl.name, cl.message].join(',')`, "true,OperationError,boom")
}

// TestServiceWorkerCrossOriginIsolatedFromCOEP verifies that a service worker's
// crossOriginIsolated capability and SharedArrayBuffer exposure follow its own
// script response's Cross-Origin-Embedder-Policy header.
func TestServiceWorkerCrossOriginIsolatedFromCOEP(t *testing.T) {
	run := func(coep, want string) {
		t.Helper()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/sw.js" {
				w.Header().Set("Content-Type", "text/javascript")
				if coep != "" {
					w.Header().Set("Cross-Origin-Embedder-Policy", coep)
				}
				w.Write([]byte(`
self.addEventListener("activate", e => e.waitUntil(clients.claim()));
self.addEventListener("message", e => {
  let sabLen = -1;
  if (typeof SharedArrayBuffer === "function") {
    sabLen = new SharedArrayBuffer(16).byteLength;
  }
  e.source.postMessage([self.crossOriginIsolated, typeof SharedArrayBuffer, sabLen].join(","));
});
`))
				return
			}
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte("<!doctype html><body></body>"))
		}))
		t.Cleanup(srv.Close)
		ld := netload.NewLoader()
		reg := webapi.NewSWRegistry(webapi.SWConfig{Loader: ld, Fonts: webapitest.Fonts(),
			Console: func(_ webapi.SWKey, level, msg string) { t.Logf("sw console %s: %s", level, msg) }})
		t.Cleanup(reg.Close)
		u, _ := url.Parse(srv.URL + "/page.html")
		key := webapi.SWKey{TopSite: "http://127.0.0.1", Origin: "http://" + u.Host}
		cli := reg.NewClient(webapi.SWClientInit{Key: key, URL: u, Secure: true})
		e := webapitest.New(t, "<!doctype html><body></body>", webapitest.Options{
			URL:    u.String(),
			Loader: ld,
			Window: webapi.Options{ServiceWorkers: reg, ServiceWorkerClient: cli},
		})
		t.Cleanup(e.W.Close)
		swRun(t, e, swActivate+`
		  const r = await navigator.serviceWorker.register("/sw.js");
		  const w = r.installing || r.waiting || r.active;
		  await waitActive(w);
		  const reply = new Promise(res => navigator.serviceWorker.onmessage = ev => res(ev.data));
		  w.postMessage("ping");
		  log.push(await reply);
		`, want)
	}

	run("require-corp", "true,function,16")
	run("credentialless", "true,function,16")
	run("", "false,undefined,-1")
}
