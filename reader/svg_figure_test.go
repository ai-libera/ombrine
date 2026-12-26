package reader

import (
	"strings"
	"testing"

	"browser/dom"
	htmlp "browser/html"
)

func TestReaderInlineSVGFigure(t *testing.T) {
	src := `<html><head><title>Architecture Diagram Article Title</title></head><body><article>
<p>` + para + `</p>
<figure>
<svg viewBox="0 0 200 100" width="200" height="100" onclick="alert(1)" style="background:url(https://evil.example/bg)">
  <title>Pipeline Diagram</title>
  <script>alert('xss')</script>
  <foreignObject width="100" height="50"><div>evil html</div></foreignObject>
  <use href="https://evil.example/x.svg#a"></use>
  <image href="https://evil.example/pixel.png" width="10" height="10"></image>
  <a href="javascript:alert(2)"><rect x="0" y="0" width="10" height="10"/></a>
  <rect x="10" y="10" width="80" height="40" fill="#eef" stroke="#333" onmouseover="bad()"/>
  <path d="M90 30 L150 30" stroke="#333" stroke-width="2" fill="url(https://evil.example/grad#g)"/>
  <text x="50" y="35">Parser</text>
</svg>
<figcaption>Figure 1: Rendering pipeline.</figcaption>
</figure>
<figure>
<svg viewBox="0 0 10 10"><script>alert(3)</script></svg>
</figure>
<p>` + para + `</p>
</article></body></html>`
	a, err := Extract(parse(t, src), Options{URL: mustURL("https://docs.example/guide")})
	if err != nil {
		t.Fatal(err)
	}
	out := htmlp.SerializeChildren(a.Content)
	for _, want := range []string{`<svg`, `viewBox="0 0 200 100"`, `<rect`, `<path`, `d="M90 30 L150 30"`, `Figure 1: Rendering pipeline.`} {
		if !strings.Contains(out, want) {
			t.Errorf("sanitized SVG figure lacks %q:\n%s", want, out)
		}
	}
	for _, bad := range []string{"<script", "alert(", "onclick", "onmouseover", "foreignObject", "foreignobject", "evil html", "<use", "<image", "evil.example", "javascript:", "style="} {
		if strings.Contains(strings.ToLower(out), strings.ToLower(bad)) {
			t.Errorf("sanitized SVG figure kept %q:\n%s", bad, out)
		}
	}
	// Only the figure with drawing content survives; the script-only SVG is dropped.
	if n := strings.Count(out, "<svg"); n != 1 {
		t.Errorf("expected 1 sanitized <svg>, got %d:\n%s", n, out)
	}
}

func TestFigureResources(t *testing.T) {
	src := `<article><p>` + para + `</p><figure><svg>
<title>Flow chart</title><desc>Steps</desc>
<defs><linearGradient id="g"><stop offset="0" stop-color="red"/></linearGradient>
<radialGradient id="rd-r" fx=".4" fy=".3" fr=".2" spreadMethod="reflect"/>
<clipPath id="c"><circle r="8"/></clipPath><mask id="m"><rect width="8"/></mask>
<marker id="arrow"><path d="M1 1"/></marker><pattern id="p"><rect width="1"/></pattern></defs>
<path fill="url(#g)" stroke="url('#rd-r')" clip-path="url(#c)" mask="url(#m)" marker-end="url(#arrow)"/>
<rect fill="url(#p)" stroke="u\72l(bad)" /><circle id="hidden"/>
</svg></figure><p>` + para + `</p></article>`
	a, err := Extract(parse(t, src), Options{Hidden: func(n *dom.Node) bool {
		switch n.LocalName {
		case "defs", "linearGradient", "radialGradient", "clipPath", "marker", "pattern", "mask", "stop", "title", "desc":
			return true
		}
		return n.ID() == "hidden"
	}})
	if err != nil {
		t.Fatal(err)
	}
	out := htmlp.SerializeChildren(a.Content)
	for _, id := range []string{"g", "rd-r", "c", "m", "arrow", "p"} {
		if !strings.Contains(out, `id="rd-`+id+`"`) || !strings.Contains(out, "url(#rd-"+id+")") {
			t.Errorf("missing reference pair %s", id)
		}
	}
	for _, s := range []string{"<stop", "<desc>", `fx=".4"`, `fy=".3"`, `fr=".2"`, `spreadMethod="reflect"`} {
		if !strings.Contains(out, s) {
			t.Errorf("missing %s", s)
		}
	}
	if strings.Contains(out, "hidden") || strings.Contains(out, "bad") || !strings.Contains(a.Text(0), "[Flow chart]") || !strings.Contains(a.Markdown(0), "[Flow chart]") {
		t.Errorf("unexpected figure %s", out)
	}
}

func TestFigureSelection(t *testing.T) {
	src := `<figure><div class="inner"><svg aria-label="Map"><rect width="10"/></svg>` + strings.Repeat("<p>"+para+"</p>", 5) + `</div><figcaption>Outside the selected div</figcaption></figure>`
	a, err := Extract(parse(t, src), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(a.Text(0), "Outside the selected div") {
		t.Fatal("fixture did not lift the inner div")
	}
	if !strings.Contains(a.Text(0), "[Map]") {
		t.Error("missing figure")
	}
	a.Content.Walk(func(n *dom.Node) bool {
		if n.Namespace == dom.NamespaceSVG && n.LocalName == "svg" {
			for p := n.Parent; p != nil; p = p.Parent {
				if p.IsHTMLElement("figure") {
					return true
				}
			}
			t.Fatal("orphaned SVG")
		}
		return true
	})
}

func TestFigureBounds(t *testing.T) {
	src := `<article><p>` + para + `</p><figure><svg aria-label="Plot"><rect/>` + strings.Repeat("<g>", 80) + "<text>deep</text>" + strings.Repeat("</g>", 80) + strings.Repeat(`<path d="`+strings.Repeat("M1 1", 1024)+`"/>`, 600) + strings.Repeat("<rect/>", 5000) + `</svg></figure><p>Following prose ` + para + `</p></article>`
	a, err := Extract(parse(t, src), Options{})
	if err != nil {
		t.Fatal(err)
	}
	out := htmlp.SerializeChildren(a.Content)
	if !strings.Contains(out, "Plot") || !strings.Contains(out, "Following prose") || strings.Contains(out, "deep") || len(out) > 1200000 || strings.Count(out, "<rect") > 2000 {
		t.Errorf("unexpected bounded output (%d bytes)", len(out))
	}
}

func TestFigureCSSReferences(t *testing.T) {
	src := `<article><p>` + para + `</p><figure><svg mask="image-set('pixel.png' 1x)">
<rect clip-path="sRc('#x')" marker-end="src('x.svg')" mask="src('pixel.png')"/>
<path mask="-webkit-image-set('pixel.png' 1x)" marker-start="red" marker-mid="none"/>
<circle fill="cross-fade(red, blue)" stroke="image('pixel.png')"/>
<ellipse fill="src('x')" stroke="image-set('pixel.png' 1x)"/>
</svg></figure><p>` + para + `</p></article>`
	a, err := Extract(parse(t, src), Options{})
	if err != nil {
		t.Fatal(err)
	}
	out := htmlp.SerializeChildren(a.Content)
	if !strings.Contains(out, `marker-mid="none"`) {
		t.Fatal("lost safe marker")
	}
	for _, bad := range []string{"src(", "image-set(", "image(", "cross-fade(", "marker-start="} {
		if strings.Contains(strings.ToLower(out), bad) {
			t.Errorf("kept %q in SVG", bad)
		}
	}
}

func TestFigureIgnoredAttributes(t *testing.T) {
	long := strings.Repeat("x", maxSVGPathAttr+1)
	src := `<article><p>` + para + `</p><figure><svg data-extra="` + long + `">
<rect style="` + long + `" width="12"/><circle ` + long[:129] + `="1" r="3"/>
</svg></figure><p>` + para + `</p></article>`
	a, err := Extract(parse(t, src), Options{})
	if err != nil {
		t.Fatal(err)
	}
	out := htmlp.SerializeChildren(a.Content)
	if !strings.Contains(out, `<rect width="12"`) || !strings.Contains(out, `<circle r="3"`) || strings.Contains(out, long[:100]) {
		t.Fatal("ignored attributes should be stripped without losing shapes")
	}
}

func TestFigurePaintFallback(t *testing.T) {
	for _, tc := range []struct{ name, value, want string }{
		{"fill", "url(#g) red", "url(#rd-g) red"},
		{"stroke", "URL('#g') none", "url(#rd-g) none"},
		{"fill", "url(#g) #fff", "url(#rd-g) #fff"},
		{"fill", "url(#g) src('x')", ""},
		{"stroke", "url(#g) url(#other)", ""},
		{"mask", "url(#m) red", ""},
		{"clip-path", "url(#c) none", ""},
	} {
		if got := svgValue(tc.name, tc.value); got != tc.want {
			t.Errorf("%s=%q got %q want %q", tc.name, tc.value, got, tc.want)
		}
	}
}
