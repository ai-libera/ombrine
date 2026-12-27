package engine

import "testing"

func TestEmbeddedSVGDocument(t *testing.T) {
	t.Parallel()
	for _, tag := range []string{"iframe", "object"} {
		t.Run(tag, func(t *testing.T) {
			s := typedServer(t, map[string][2]string{
				"/": {"text/html", `<!doctype html><body><script>
 const f = document.createElement("` + tag + `");
 f.onload = function() {
   const d = f.getSVGDocument();
   if (!d) return console.log("loaded:null");
   const text = d.querySelector("text");
   text.parentNode.removeChild(text);
   console.log("loaded:" + [d === f.contentDocument, d.contentType, d.querySelector("text") === null].join(","));
 };
 f[f.localName === "object" ? "data" : "src"] = "/drawing";
 document.body.appendChild(f);
 </script>`},
				"/drawing": {"image/svg+xml", `<svg xmlns="http://www.w3.org/2000/svg"><text>Hello</text></svg>`},
			})
			tp := newWebPage(t)
			tp.load(s.URL + "/")
			if !tp.logs.has("log loaded:true,image/svg+xml,true") {
				t.Errorf("embedded document: %v", tp.logs.get("log "))
			}
		})
	}
}

func TestEmbeddedSVGPolicy(t *testing.T) {
	t.Parallel()
	const drawing = `<svg xmlns="http://www.w3.org/2000/svg"><script>document.documentElement.setAttribute("ran","yes")</script></svg>`
	other := typedServer(t, map[string][2]string{"/": {"image/svg+xml", drawing}})
	s := newCSPServer(t, map[string]cspPage{
		"/": {body: `<!doctype html><body>
 <object data="/restricted" type="image/svg+xml"></object>
 <object data="` + other.URL + `/"></object>
 <object data="/html"></object>
 <object data="/active"></object>
 <script>
 window.onload = function() {
   const [restricted, remote, html, active] = document.querySelectorAll("object");
   console.log("active:" + active.contentDocument.documentElement.hasAttribute("ran"));
   console.log("restricted:" + restricted.contentDocument.documentElement.hasAttribute("ran"));
   console.log("remote:" + (remote.getSVGDocument() === null && remote.contentDocument === null));
   console.log("fallback:" + (html.contentDocument === null));
 };
 </script>`},
		"/active":     {ct: "image/svg+xml", body: drawing},
		"/restricted": {ct: "image/svg+xml", hdr: cspHdr("script-src 'none'"), body: drawing},
		"/html":       {ct: "text/html", body: `<script>console.log("unexpected")</script>`},
	})
	tp := newWebPage(t)
	tp.load(s.URL + "/")
	for _, want := range []string{"log active:true", "log restricted:false", "log remote:true", "log fallback:true"} {
		if !tp.logs.has(want) {
			t.Errorf("missing %s in %v", want, tp.logs.get("log "))
		}
	}
}
