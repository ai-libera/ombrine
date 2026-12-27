package engine

import (
	"image"

	"browser/dom"
	"browser/layout"
)

var (
	_ layout.ElementImageProvider        = provider{}
	_ layout.ElementImageLoadingProvider = provider{}
)

// ElementImage implements layout.ElementImageProvider: the image of an
// <img> element's current request (HTML "update the image data": the
// srcset/<picture> candidate selected by updateImage, in the request mode
// of its crossorigin attribute; a pending request replaces it only when it
// completes). Layout uses it instead of guessing a URL from the
// attributes, so laying out an image whose selected source is still
// loading never starts another fetch (the first srcset candidate, or a
// no-cors duplicate of a CORS request). Elements of SVG image documents
// are not handled here: they keep svgImageProvider's restricted path.
func (pr provider) ElementImage(n *dom.Node) (image.Image, *dom.Document, bool) {
	ds := pr.ds
	if n == nil || !n.IsHTMLElement("img") || ds.isSVGImageDoc(n.OwnerDocument) {
		return nil, nil, false
	}
	sel, ok := ds.imgCurrent(n)
	if !ok && !ds.lazyDeferred(n) {
		ds.updateImage(n)
		sel, _ = ds.imgCurrent(n)
	}
	e := ds.images[sel]
	if sel != "" && e != nil && e.state == imgLoading {
		// the source changed: the old image stays until the new one
		// completes (imghold.go)
		if s, he, ok := ds.heldImage(n); ok {
			if s.img != nil {
				ds.noteMipSource(he)
			}
			return s.img, s.svg, true
		}
	}
	if sel == "" || e == nil || e.state != imgOK {
		return nil, nil, true
	}
	if e.img != nil {
		ds.noteMipSource(e) // reductions may be cached (paintcache.go)
		return e.img, nil, true
	}
	return nil, e.svg, true
}

// PrepareImage restores a bitmap retained by layout. A preview job can
// outlive its pixels, and foreignObject builds its own tree during paint.
// Use the original source even if the element has since changed its URL.
func (pr provider) PrepareImage(tree *layout.Tree, src *image.RGBA) {
	ds := pr.ds
	if e := ds.pcache.srcs[src]; e != nil && e.state == imgOK {
		capture := !ds.p.captureUntil.IsZero()
		// Only ordinary screen images participate in prepareImages.
		// Another consumer can share their URL or retain an evicted box.
		if !capture && tree == ds.tree && !e.bgUse {
			return
		}
		if ds.useImage(e) && src == e.unorient {
			ds.syncUnoriented(e)
			if capture && src.Stride == 0 {
				ds.p.captureErr = errCaptureImage
			}
		}
	}
}

// ElementImageLoading implements layout.ElementImageLoadingProvider: n's
// current request is still loading, or its lazy load is deferred (it has
// no image yet but is not broken). Layout then gives it no room and does
// not paint its alt text, as Chromium does until the request fails.
func (pr provider) ElementImageLoading(n *dom.Node) bool {
	ds := pr.ds
	if n == nil || !n.IsHTMLElement("img") || ds.isSVGImageDoc(n.OwnerDocument) {
		return false
	}
	sel, ok := ds.imgCurrent(n)
	if !ok || sel == "" {
		return ds.lazyDeferred(n)
	}
	e := ds.images[sel]
	return e != nil && e.state == imgLoading
}
