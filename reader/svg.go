package reader

import (
	"strings"

	"browser/dom"
)

// Inline SVG figures (<figure><svg>...</svg></figure>): strictly
// allowlisted static vector drawings only. Scripts, styles, event
// handlers, foreignObject, external references (href, xlink:href,
// <use>, <image>, external url(...)) and animation elements are dropped.

const (
	maxSVGNodes     = 2000
	maxSVGBytes     = 1 << 20
	maxSVGDepth     = 32
	maxSVGPathAttr  = 65536
	maxSVGSmallAttr = 256
)

// allowSVGTags maps lowercase SVG element names to their canonical
// SVG local names.
var allowSVGTags = map[string]string{
	"svg":            "svg",
	"g":              "g",
	"defs":           "defs",
	"title":          "title",
	"desc":           "desc",
	"path":           "path",
	"rect":           "rect",
	"circle":         "circle",
	"ellipse":        "ellipse",
	"line":           "line",
	"polyline":       "polyline",
	"polygon":        "polygon",
	"text":           "text",
	"tspan":          "tspan",
	"lineargradient": "linearGradient",
	"radialgradient": "radialGradient",
	"stop":           "stop",
	"clippath":       "clipPath",
	"mask":           "mask",
	"marker":         "marker",
	"pattern":        "pattern",
}

// svgShapeTags are drawing elements: an SVG figure with none left after
// sanitization is dropped.
var svgShapeTags = map[string]bool{
	"path":     true,
	"rect":     true,
	"circle":   true,
	"ellipse":  true,
	"line":     true,
	"polyline": true,
	"polygon":  true,
	"text":     true,
}

// svgTextTags are SVG elements whose text content is kept.
var svgTextTags = map[string]bool{
	"title": true,
	"desc":  true,
	"text":  true,
	"tspan": true,
}

// allowSVGAttrs maps lowercase SVG attribute names to their canonical
// names. Presentation and geometry attributes only; no scripts, styles
// or external references.
var allowSVGAttrs = map[string]string{
	"viewbox":             "viewBox",
	"width":               "width",
	"height":              "height",
	"preserveaspectratio": "preserveAspectRatio",
	"d":                   "d",
	"x":                   "x",
	"y":                   "y",
	"x1":                  "x1",
	"y1":                  "y1",
	"x2":                  "x2",
	"y2":                  "y2",
	"cx":                  "cx",
	"cy":                  "cy",
	"r":                   "r",
	"rx":                  "rx",
	"ry":                  "ry",
	"points":              "points",
	"fill":                "fill",
	"fill-opacity":        "fill-opacity",
	"fill-rule":           "fill-rule",
	"stroke":              "stroke",
	"stroke-width":        "stroke-width",
	"stroke-opacity":      "stroke-opacity",
	"stroke-linecap":      "stroke-linecap",
	"stroke-linejoin":     "stroke-linejoin",
	"stroke-dasharray":    "stroke-dasharray",
	"stroke-dashoffset":   "stroke-dashoffset",
	"stroke-miterlimit":   "stroke-miterlimit",
	"opacity":             "opacity",
	"transform":           "transform",
	"font-size":           "font-size",
	"font-family":         "font-family",
	"font-weight":         "font-weight",
	"font-style":          "font-style",
	"text-anchor":         "text-anchor",
	"dominant-baseline":   "dominant-baseline",
	"dx":                  "dx",
	"dy":                  "dy",
	"offset":              "offset",
	"stop-color":          "stop-color",
	"stop-opacity":        "stop-opacity",
	"fx":                  "fx",
	"fy":                  "fy",
	"fr":                  "fr",
	"spreadmethod":        "spreadMethod",
	"gradientunits":       "gradientUnits",
	"gradienttransform":   "gradientTransform",
	"markerwidth":         "markerWidth",
	"markerheight":        "markerHeight",
	"refx":                "refX",
	"refy":                "refY",
	"orient":              "orient",
	"clippathunits":       "clipPathUnits",
	"maskunits":           "maskUnits",
	"maskcontentunits":    "maskContentUnits",
	"patternunits":        "patternUnits",
	"patterncontentunits": "patternContentUnits",
	"patterntransform":    "patternTransform",
	"clip-path":           "clip-path",
	"mask":                "mask",
	"marker-start":        "marker-start",
	"marker-mid":          "marker-mid",
	"marker-end":          "marker-end",
	"id":                  "id",
	"role":                "role",
	"aria-label":          "aria-label",
}

// copySVG keeps the drawing separate from the article tree. Walk siblings
// lazily so even a very wide defs list needs only depth-sized storage.
func (c *copier) copySVG(root *dom.Node, start int) *node {
	visits := 0
	drawn := false
	var copyNode func(*dom.Node, int, bool) *node
	copyNode = func(s *dom.Node, depth int, resource bool) *node {
		if depth > maxSVGDepth || depth+start > c.lim.MaxDepth {
			return nil
		}
		c.nodes++
		if s.Type == dom.TextNode || s.Type == dom.CDATASectionNode {
			if len(s.Data) > 65536 || len(s.Data) > c.lim.MaxTextBytes-c.text {
				return nil
			}
			c.text += len(s.Data)
			return &node{text: s.Data}
		}
		if s.Type != dom.ElementNode || s.Namespace != dom.NamespaceSVG || len(s.LocalName) > 32 || len(s.Attrs) > 64 {
			return nil
		}
		tag := allowSVGTags[strings.ToLower(s.LocalName)]
		if tag == "" || (depth > 0 && tag == "svg") {
			return nil
		}
		// The UA hides definitions and metadata even when referenced.
		switch tag {
		case "defs", "clipPath", "marker", "pattern", "mask", "linearGradient", "radialGradient", "stop", "title", "desc":
			resource = true
		}
		for _, a := range s.Attrs {
			// Long names and oversized values are skipped without scanning.
			// Charge class and aria-hidden in full since isHidden reads them.
			cost := 64 + min(len(a.Name), 128)
			if len(a.Value) <= maxSVGPathAttr || a.Name == "class" || a.Name == "aria-hidden" {
				if len(a.Value) > maxSVGBytes-c.svgBytes {
					return nil
				}
				cost += len(a.Value)
			}
			if cost > maxSVGBytes-c.svgBytes {
				return nil
			}
			c.svgBytes += cost
		}
		if !resource && c.isHidden(s, tag) {
			return nil
		}
		n := &node{tag: tag}
		if !resource && svgShapeTags[tag] {
			drawn = true
		}
		for _, a := range s.Attrs {
			if a.Namespace != "" || len(a.Name) > 128 || len(a.Value) > maxSVGPathAttr {
				continue
			}
			name := allowSVGAttrs[strings.ToLower(a.Name)]
			if name == "" {
				continue
			}
			if v := svgValue(name, a.Value); v != "" {
				n.set(name, v)
			}
		}
		for k := s.FirstChild; k != nil; k = k.NextSibling {
			if visits >= maxSVGNodes-1 || c.nodes >= c.lim.MaxNodes || c.visits >= 4*c.lim.MaxNodes {
				break
			}
			visits++
			c.visits++
			if k.Type != dom.ElementNode && !svgTextTags[tag] {
				continue
			}
			if (tag == "title" || tag == "desc") && k.Type == dom.ElementNode {
				continue
			}
			if child := copyNode(k, depth+1, resource); child != nil {
				n.appendChild(child)
			}
		}
		return n
	}
	n := copyNode(root, 0, false)
	if !drawn {
		return nil
	}
	return n
}

// Rewrite IDs and fragment references once, before the drawing is stored.
func svgValue(name, v string) string {
	if name != "d" && name != "points" && len(v) > maxSVGSmallAttr {
		return ""
	}
	v = strings.TrimSpace(v)
	if name == "id" {
		return sanitizeID(v)
	}
	lower := strings.ToLower(v)
	for _, fn := range []string{"src(", "image-set(", "image(", "cross-fade(", "expression("} {
		if strings.Contains(lower, fn) {
			return ""
		}
	}
	if name == "aria-label" {
		return v
	}
	if strings.ContainsAny(v, "<>;{}\\/@\x00") {
		return ""
	}
	if strings.HasPrefix(lower, "url(") {
		switch name {
		case "fill", "stroke", "clip-path", "mask", "marker-start", "marker-mid", "marker-end":
		default:
			return ""
		}
		ref, tail, ok := strings.Cut(v[4:], ")")
		if !ok {
			return ""
		}
		ref = strings.TrimSpace(ref)
		if len(ref) >= 2 && (ref[0] == '"' || ref[0] == '\'') && ref[0] == ref[len(ref)-1] {
			ref = ref[1 : len(ref)-1]
		}
		if !strings.HasPrefix(ref, "#") {
			return ""
		}
		id := sanitizeID(ref[1:])
		if id == "" {
			return ""
		}
		paint := "url(#" + id + ")"
		if tail == "" {
			return paint
		}
		// Limit fallback paint to a single keyword or hex color.
		if name != "fill" && name != "stroke" {
			return ""
		}
		tail = strings.TrimSpace(tail)
		for i, r := range tail {
			if !(i == 0 && r == '#' || '0' <= r && r <= '9' || 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z') {
				return ""
			}
		}
		return paint + " " + tail
	}
	switch name {
	case "mask", "marker-start", "marker-mid", "marker-end":
		if lower != "none" {
			return ""
		}
	}
	if strings.Contains(lower, "url") || strings.Contains(v, ":") {
		return ""
	}
	return v
}

func insideFigure(n *dom.Node) bool {
	for i := 0; n != nil && i < 128; i, n = i+1, n.Parent {
		if n.IsHTMLElement("figure") {
			return true
		}
	}
	return false
}

// Only copySVG creates these trees, with bounded depth and canonical names.
func (b *builder) appendSVG(parent *dom.Node, n *node) {
	if b.nodes >= b.max {
		return
	}
	if n.isText() {
		b.append(parent, b.doc.CreateTextNode(n.text))
		return
	}
	el, err := b.doc.CreateElementNS(dom.NamespaceSVG, n.tag)
	if err != nil {
		return
	}
	for _, a := range n.attrs {
		el.SetAttribute(a.k, a.v)
	}
	b.append(parent, el)
	for k := n.first; k != nil; k = k.next {
		b.appendSVG(el, k)
	}
}

// svgFigureLabel returns the accessible label of an SVG figure (<title>
// child or aria-label) for plain-text and Markdown output.
func svgFigureLabel(n *dom.Node) string {
	if lbl := cleanSpace(n.GetAttr("aria-label")); lbl != "" {
		return clip(lbl, 200)
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == dom.ElementNode && c.Namespace == dom.NamespaceSVG && c.LocalName == "title" {
			if t := cleanSpace(domText(c, 500)); t != "" {
				return clip(t, 200)
			}
		}
	}
	return ""
}
