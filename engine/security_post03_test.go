package engine

import (
	"net/url"
	"testing"
)

// Exercise the new SVG object document route through policy enforcement,
// including a positive control so a broken object loader cannot pass.
func TestPost03SVGObjectCSPBoundary(t *testing.T) {
	t.Parallel()
	const svg = `<svg xmlns="http://www.w3.org/2000/svg"><script>console.log('POST03_SVG_RAN')</script></svg>`
	for _, tc := range []struct {
		name, policy string
		allowed      bool
	}{
		{"allowed", "object-src 'self'; frame-src 'none'", true},
		{"objectDenied", "object-src 'none'; frame-src *", false},
		{"defaultDenied", "default-src 'none'; script-src 'unsafe-inline'; frame-src *", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newCSPServer(t, map[string]cspPage{
				"/":        {hdr: cspHdr(tc.policy), body: `<object type="image/svg+xml" data="/drawing"></object>`},
				"/drawing": {ct: "image/svg+xml", body: svg},
			})
			tp := newWebPage(t)
			tp.load(s.URL + "/")
			tp.settle()
			if got := s.got("/drawing"); got != tc.allowed {
				t.Errorf("SVG fetched = %v, want %v", got, tc.allowed)
			}
			if got := tp.logs.has("log POST03_SVG_RAN"); got != tc.allowed {
				t.Errorf("SVG executed = %v, want %v; logs: %v", got, tc.allowed, tp.logs.get(""))
			}
		})
	}
}

func TestPost03SVGObjectOpaqueSandbox(t *testing.T) {
	t.Parallel()
	s := newCSPServer(t, map[string]cspPage{
		"/": {body: `<object data="/drawing"></object><script>
window.onload = function() {
  console.log('POST03_PARENT_DENIED:' + (document.querySelector('object').contentDocument === null));
};</script>`},
		"/drawing": {ct: "image/svg+xml", hdr: cspHdr("sandbox allow-scripts"), body: `<svg xmlns="http://www.w3.org/2000/svg"><script>
console.log('POST03_ORIGIN:' + origin);
try { parent.document.body; console.log('POST03_PARENT_READ'); }
catch(e) { console.log('POST03_CHILD_DENIED:' + e.name); }
</script></svg>`},
	})
	tp := newWebPage(t)
	tp.load(s.URL + "/")
	tp.settle()
	for _, want := range []string{"POST03_ORIGIN:null", "POST03_CHILD_DENIED:SecurityError", "POST03_PARENT_DENIED:true"} {
		if !tp.logs.has("log " + want) {
			t.Errorf("missing %s; logs: %v", want, tp.logs.get(""))
		}
	}
	if tp.logs.has("log POST03_PARENT_READ") {
		t.Error("sandboxed SVG read its parent's document")
	}
}

func TestPost03SVGObjectLocalCSPInheritance(t *testing.T) {
	t.Parallel()
	const svg = `<svg xmlns="http://www.w3.org/2000/svg"><script>console.log('POST03_INHERITED_SCRIPT')</script></svg>`
	s := newCSPServer(t, map[string]cspPage{
		"/": {hdr: cspHdr("script-src 'none'; object-src data:"), body: `<object type="image/svg+xml" data="data:image/svg+xml,` + url.PathEscape(svg) + `"></object>`},
	})
	tp := newWebPage(t)
	tp.load(s.URL + "/")
	tp.settle()
	tp.do(func(d *Doc) {
		if len(d.ds.frames) != 1 {
			t.Errorf("expected a loaded SVG object, got %d frames", len(d.ds.frames))
			return
		}
		for _, child := range d.ds.frames {
			if child.doc.ContentType != "image/svg+xml" || child.cspList().Empty() {
				t.Error("local SVG lost its document type or inherited CSP")
			}
		}
	})
	if tp.logs.has("log POST03_INHERITED_SCRIPT") {
		t.Error("local SVG executed despite inherited script-src 'none'")
	}
}
