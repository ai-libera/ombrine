package svg

import (
	"net/url"
	"strings"

	"browser/dom"
	"browser/style"
)

// ExternalDocuments is optionally implemented by a resource.Provider that
// loads external SVG resource documents for <use href="file.svg#id">
// (SVG 2 §5.6). The engine fetches them in CORS mode "same-origin",
// parses them once per page without scripting or subresources, and
// repaints when one arrives. SVG documents rendered as images get a
// restricted provider without it, so they never load external documents.
type ExternalDocuments interface {
	// SVGResource returns the parsed document at url (absolute, without
	// fragment); ok=false while it loads, or if it is refused or broken.
	SVGResource(url string) (doc *dom.Document, ok bool)
}

// useTarget resolves a <use> element's href: a same-document element, or
// an element of an external SVG resource document from the provider.
// Content of an external document may only refer within that document.
func (r *renderer) useTarget(n *dom.Node) *dom.Node {
	if t := r.hrefElement(n); t != nil || r.ext != nil {
		return t
	}
	h, ok := r.href(n)
	if !ok {
		return nil
	}
	u, id := ExternalRef(n.OwnerDocument, h)
	if u == "" {
		return nil
	}
	ed, ok := r.res.(ExternalDocuments)
	if !ok {
		return nil
	}
	doc, ok := ed.SVGResource(u)
	if !ok || doc == nil || doc == r.doc {
		return nil
	}
	t := doc.GetElementByID(id)
	if t == nil || t.Type != dom.ElementNode || t.Namespace != dom.NamespaceSVG {
		return nil
	}
	return t
}

// ExternalRef splits a <use> href into the absolute URL of an external
// document (resolved against doc's base URL, without fragment) and the
// target id; u is "" for same-document references and unusable values.
// The engine calls it when a <use> is inserted or its href changes, so
// the document starts loading before the first paint.
func ExternalRef(doc *dom.Document, href string) (u, id string) {
	h := strings.TrimSpace(href)
	i := strings.IndexByte(h, '#')
	if i <= 0 || i == len(h)-1 || len(h) > 8192 || doc == nil {
		return "", ""
	}
	ref, err := url.Parse(h[:i])
	if err != nil {
		return "", ""
	}
	abs := ref
	if base := doc.BaseURL(); base != nil {
		abs = base.ResolveReference(ref)
	}
	if !abs.IsAbs() {
		return "", ""
	}
	abs.Fragment, abs.RawFragment = "", ""
	u = abs.String()
	self := doc.URL
	if j := strings.IndexByte(self, '#'); j >= 0 {
		self = self[:j]
	}
	if u == self {
		return "", ""
	}
	return u, unescapeID(h[i+1:])
}

const maxExternalStylers = 64

// stylerFor returns a styler backed by doc's own stylesheets so elements
// instanced from an external resource document match that document's <style>
// sheets (and not the host document's) while still inheriting from the <use>.
func (r *renderer) stylerFor(doc *dom.Document) *styler {
	if doc == nil || doc == r.doc {
		return r.st
	}
	if st, ok := r.extStylers[doc]; ok {
		return st
	}
	if len(r.extStylers) >= maxExternalStylers || !r.charge(10) {
		return newStyler(nil)
	}
	rs := style.NewResolver(doc)
	if r.rs != nil && r.rs.Engine != nil {
		if stop := r.rs.Engine.Interrupt; stop != nil {
			rs.Engine.Interrupt = func() bool { return stop() || doc.Interrupted() }
		}
		rs.SetMedia(r.rs.Engine.Media())
		rs.ForcedColors = r.rs.ForcedColors
		rs.ForcedPalette = r.rs.ForcedPalette
		rs.ForcedDark = r.rs.ForcedDark
	}
	st := newStyler(rs)
	st.rd = r
	if r.extStylers == nil {
		r.extStylers = map[*dom.Document]*styler{}
	}
	r.extStylers[doc] = st
	return st
}

// enterDoc makes t's document the one local references (#id) and styles
// resolve in while an instance of t is processed, if t is in an external
// document; the returned function restores the previous one.
func (r *renderer) enterDoc(t *dom.Node) func() {
	prev := r.ext
	prevSt := r.st
	if t != nil && t.OwnerDocument != nil && t.OwnerDocument != r.doc {
		r.ext = t.OwnerDocument
		r.st = r.stylerFor(t.OwnerDocument)
	}
	return func() {
		r.ext = prev
		r.st = prevSt
	}
}

// extAllowsURL reports whether content being rendered may load url:
// inside an external resource document only data: URLs (it is a resource
// document: no subresource requests, like an SVG image).
func (r *renderer) extAllowsURL(u string) bool {
	if r.ext == nil {
		return true
	}
	u = strings.TrimSpace(u)
	return len(u) >= 5 && strings.EqualFold(u[:5], "data:")
}
