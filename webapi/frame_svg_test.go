package webapi_test

import "testing"

func TestFrameSVGDocument(t *testing.T) {
	parent, child := newFramePair(t)
	parent.Run("var frame = document.querySelector('iframe')")
	parent.Expect("frame.getSVGDocument() === null", "true")
	child.Run(`document.replaceChild(document.createElementNS("http://www.w3.org/2000/svg", "svg"), document.documentElement)`)
	child.Host.Doc.IsHTML = false
	child.Host.Doc.ContentType = "image/svg+xml"
	parent.Expect("frame.getSVGDocument() === frame.contentDocument && frame.contentDocument !== null", "true")
}
