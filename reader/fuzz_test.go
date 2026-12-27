package reader

import (
	"net/url"
	"strings"
	"testing"

	"browser/dom"
	htmlp "browser/html"
)

func validReaderHTTPURL(s string) bool {
	u, err := url.Parse(s)
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	return u.Opaque == "" && !u.OmitHost && u.Hostname() != "" && u.User == nil
}

// FuzzExtract runs the extractor, the page builder and the text
// renderers on arbitrary HTML: no panics, no hangs, and the reader page
// never carries scripts, event handlers or javascript: URLs.
func FuzzExtract(f *testing.F) {
	f.Add(newsPage())
	f.Add(`<article><p>` + para + `</p><figure><svg mask="image-set('x' 1x)"><rect clip-path="src('#x')"/></svg></figure><p>` + para + `</p></article>`)
	f.Add(`<figure><div class="inner"><svg><rect width="8"/></svg>` + strings.Repeat("<p>"+para+"</p>", 5) + `</div><figcaption>Caption</figcaption></figure>`)
	f.Add(`<article><p>` + para + `</p><p>` + para + `</p><p>` + para + `</p></article>`)
	f.Add(`<div>` + strings.Repeat("<div><p>"+para+"</p>", 30) + `</div>`)
	f.Add(`<p>a<br><br>b<br><br><img data-src="/x.jpg"><picture><source srcset="a 1x, b 2x"></picture></p>`)
	f.Add(`<table><tr><td><table><tr><td>` + para + `</td></tr></table></td></tr></table>`)
	f.Add(`<html><head><script type="application/ld+json">[{"@type":"Article","headline":"h","author":{"name":"n"}}]</script></head><body><pre>` + para + `</pre></body></html>`)
	f.Add(`<main><div role="dialog"><p>cookie</p></div><div class="m"><div><span>Ann Lee</span><span>Engineer</span></div></div>` +
		`<div class="m"><div><span>Ann Lee</span><span>Engineer</span></div></div><p>a` + "\uFFF9漢字\uFFFAかんじ\uFFFB" +
		`b<a href="/x">line one of the song here</a><br><a href="/y">line two of the song here</a><br></p></main>`)
	f.Fuzz(func(t *testing.T, src string) {
		if len(src) > 1<<18 {
			return
		}
		doc := htmlp.ParseString(src, htmlp.ParseOptions{URL: "https://fuzz.example/a/b"})
		Probe(doc, nil)
		a, err := Extract(doc, Options{URL: mustURL("https://fuzz.example/a/b"), Limits: Limits{MaxSteps: 5_000_000}})
		if err != nil {
			return
		}
		page := a.Page(DefaultPageOptions())
		_ = a.Markdown(1 << 20)
		_ = a.Text(1 << 20)
		pd := htmlp.ParseString(page, htmlp.ParseOptions{})
		pd.Walk(func(n *dom.Node) bool {
			if n.Type != dom.ElementNode {
				return true
			}
			switch n.LocalName {
			case "script", "iframe", "object", "embed", "form", "input", "link", "meta", "base", "frame", "math":
				if n.LocalName == "meta" && n.Parent != nil && n.Parent.LocalName == "head" {
					return true
				}
				t.Fatalf("reader page has <%s>", n.LocalName)
			case "svg":
				inFig := false
				for p := n.Parent; p != nil; p = p.Parent {
					if p.Type == dom.ElementNode && p.LocalName == "figure" {
						inFig = true
						break
					}
				}
				if !inFig {
					t.Fatalf("reader page has <svg> outside <figure>")
				}
			case "style":
				if n.Parent == nil || n.Parent.LocalName != "head" {
					t.Fatalf("reader page has <style> outside head")
				}
			}
			if n.Namespace == dom.NamespaceSVG {
				if _, ok := allowSVGTags[strings.ToLower(n.LocalName)]; !ok {
					t.Fatalf("reader page has disallowed SVG element <%s>", n.LocalName)
				}
			}
			for _, at := range n.Attrs {
				if n.Namespace == dom.NamespaceSVG {
					v := strings.ToLower(at.Value)
					if strings.Contains(v, "src(") || strings.Contains(v, "image-set(") {
						t.Fatalf("reader SVG has %s=%q", at.Name, at.Value)
					}
				}
				if strings.HasPrefix(at.Name, "on") || at.Name == "style" || at.Name == "srcdoc" || at.Name == "formaction" {
					t.Fatalf("reader page has %s on <%s>", at.Name, n.LocalName)
				}
				switch at.Name {
				case "href":
					v := strings.TrimSpace(at.Value)
					lv := strings.ToLower(v)
					if !(strings.HasPrefix(lv, "mailto:") || strings.HasPrefix(lv, "#") || validReaderHTTPURL(v)) {
						t.Fatalf("reader page has %s=%q", at.Name, at.Value)
					}
				case "src":
					v := strings.TrimSpace(at.Value)
					lv := strings.ToLower(v)
					if !(strings.HasPrefix(lv, "data:image/") || validReaderHTTPURL(v)) {
						t.Fatalf("reader page has %s=%q", at.Name, at.Value)
					}
				case "srcset":
					for _, cand := range strings.Split(at.Value, ",") {
						f := strings.Fields(cand)
						if len(f) == 0 || !validReaderHTTPURL(f[0]) {
							t.Fatalf("reader page has %s=%q", at.Name, at.Value)
						}
					}
				}
			}
			return true
		})
	})
}
