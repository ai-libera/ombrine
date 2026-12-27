package layout

import (
	"fmt"
	"strconv"
	"strings"

	"browser/css"
	"browser/dom"
	"browser/gfx"
	"browser/internal/geom"
	"browser/layout/fc"
)

// Inspection reads one existing layout on its owner loop. Never call
// displayList, PaintLayers, worldMatrix or DOM/style queries here: they can
// materialize a lazy list, change caches or invoke embedder callbacks.
const (
	inspectMaxItems = 16384 // maximum prefix visited in either view
	inspectMaxRows  = 128
	inspectMaxClips = 8
)

// InspectPage is a window into the box tree or display list. Offset is
// zero-based. Total counts the inspectable prefix; Limited reports a
// longer list. Match is a one-based row ID, zero if no match was found.
// Pending means the data has not been built. Layers counts the layers of
// the current cached compositing plan (zero without such a plan).
type InspectPage struct {
	Rows                         []InspectRow
	Offset, Total, Match, Layers int
	Limited, Pending             bool
}

// InspectRow IDs are one-based within a single layout. Parent identifies
// the enclosing box or effect group. Other links to the same box in the
// opposite view (the first command for a box). Layer is a one-based plan
// index. Zero indicates no link or layer. Rect uses absolute layout CSS
// pixels, before spatial transforms and scrolling. Node, when present,
// belongs to the tree's document and must stay on the document loop.
type InspectRow struct {
	ID, Parent, Depth, Other, Layer int
	Kind, Detail                    string
	Node                            *dom.Node
	Rect                            geom.Rect
	HasRect, Anonymous              bool
	Clips                           []InspectClip
	Model                           *InspectBoxModel
}

// InspectBoxModel is the used box model in CSS pixels. Sides are top,
// right, bottom, left. The sizes are the content area, excluding gutters.
// Each wrapper has its own model, including anonymous boxes.
type InspectBoxModel struct {
	Margin, Border, Padding [4]float64
	Width, Height           float64
}

// InspectClip describes a clip in its layout space. Paths use their
// bounds. Rows list the nearest clips first.
type InspectClip struct {
	Kind string
	Rect geom.Rect
}

func (p *InspectPage) window(offset, limit int) {
	if limit <= 0 || limit > inspectMaxRows {
		limit = inspectMaxRows
	}
	if p.Match > 0 {
		offset = (p.Match - 1) / limit * limit
	}
	if offset >= p.Total {
		offset = max(p.Total-1, 0) / limit * limit
	}
	p.Offset = max(0, offset)
	p.Rows = make([]InspectRow, 0, min(limit, p.Total-p.Offset))
}

// InspectBoxes returns box-tree preorder, including anonymous wrappers,
// generated content and outside markers. The maximum page size is 128.
func (t *Tree) InspectBoxes(offset, limit int) InspectPage {
	return t.inspectBoxes(offset, limit, nil)
}

// InspectBoxesFor selects the page of the element's principal box.
func (t *Tree) InspectBoxesFor(node *dom.Node, limit int) InspectPage {
	return t.inspectBoxes(0, limit, node)
}

// Walk with O(depth) scratch even for a root with millions of children.
// No recursion beyond the same stop used by subStats for generated boxes.
func (t *Tree) inspectWalk(visit func(*Box, int, int, int)) (count int, limited bool) {
	var walk func(*Box, int, int) bool
	walk = func(b *Box, parent, depth int) bool {
		if b == nil || count >= inspectMaxItems || depth > maxBoxDepth+64 {
			return false
		}
		count++
		id := count
		visit(b, id, parent, depth)
		if m := b.marker(); m != nil && !walk(m, id, depth+1) {
			return false
		}
		for _, child := range b.Kids {
			if !walk(child, id, depth+1) {
				return false
			}
		}
		return true
	}
	if t.Root != nil {
		limited = !walk(t.Root, 0, 0)
	}
	return count, limited
}

func (t *Tree) inspectBoxes(offset, limit int, node *dom.Node) (p InspectPage) {
	if t == nil || t.consumed {
		p.Pending = true
		return
	}
	p.Total, p.Limited = t.inspectWalk(func(b *Box, id, _, _ int) {
		if node != nil && b.Node == node && node.OwnerDocument == t.doc && (p.Match == 0 || b == t.boxOf[node]) {
			p.Match = id
		}
	})
	p.window(offset, limit)
	// Index only the requested rows. A single bounded display-list scan
	// supplies both cross-links and the union of inline/text fragments.
	rows := make(map[*Box]int, cap(p.Rows))
	t.inspectWalk(func(b *Box, id, parent, depth int) {
		if id <= p.Offset || len(p.Rows) == cap(p.Rows) {
			return
		}
		r := InspectRow{ID: id, Parent: parent, Depth: depth, Kind: inspectBoxNames[b.kind]}
		t.inspectBoxInfo(&r, b)
		if b.kind != kindInline && b.kind != kindText {
			r.Rect = borderRect(b)
			r.HasRect = finiteRect(r.Rect)
			if r.HasRect {
				r.inspectModel(b)
			}
		}
		if b.sc {
			r.note("stacking-context")
		}
		if b.Style != nil && !b.Style.ZIndex.Auto && b.kind != kindText {
			r.note("z-index=" + b.Style.ZIndex.String())
		}
		if b.isoGroup {
			r.note("isolation")
		}
		if b.fixed {
			r.note("fixed")
		} else if b.abspos {
			r.note("absolute")
		}
		if b.float != css.FloatNone {
			r.note("float")
		}
		if len(b.lines) > 0 {
			r.note("lines=" + strconv.Itoa(len(b.lines)))
		}
		if b.cclip != b.clip {
			r.note("content-clip")
		}
		r.inspectClips(b.cclip)
		rows[b] = len(p.Rows)
		p.Rows = append(p.Rows, r)
	})
	if t.dlLazy || t.dl == nil {
		return
	}
	for i := range min(len(t.dl.items), inspectMaxItems) {
		it := &t.dl.items[i]
		j, ok := rows[it.box]
		if !ok {
			continue
		}
		r := &p.Rows[j]
		if r.Other == 0 {
			r.Other = i + 1
		}
		fragment := it.kind == dText && it.box.kind == kindText || it.kind == dInlineBox && it.box.kind == kindInline
		if fragment && finiteRect(it.rect) {
			if r.HasRect {
				r.Rect = r.Rect.Union(it.rect)
			} else {
				r.HasRect = true
				if len(t.dl.items) > inspectMaxItems {
					r.note("fragments…")
				}
				r.Rect = it.rect
			}
		}
	}
	return
}

func (r *InspectRow) inspectModel(b *Box) {
	// Vertical subtrees can store logical sides. BoxEdges would need
	// the original style from the resolver to unrotate these. Omit
	// the diagram to keep inspection passive.
	for a, i := b, 0; a != nil; a, i = a.Parent, i+1 {
		if a.vert != vertNone || i > maxBoxDepth+64 {
			return
		}
	}
	sides := func(e fc.Edges) [4]float64 { return [4]float64{e.Top, e.Right, e.Bottom, e.Left} }
	padding := b.padding
	if w, h := b.sbW(), b.sbH(); w > 0 || h > 0 {
		padding.Right, padding.Bottom = max(0, padding.Right-w), max(0, padding.Bottom-h)
		r.note(fmt.Sprintf("scrollbar-gutter=%.5g × %.5g", w, h))
	}
	r.Model = &InspectBoxModel{
		Margin: sides(b.margin), Border: sides(b.border), Padding: sides(padding),
		Width: b.contentW(), Height: b.contentH(),
	}
}

var inspectBoxNames = [...]string{
	kindBlock: "block", kindInline: "inline", kindText: "text", kindBR: "br", kindWBR: "wbr", kindReplaced: "replaced",
	kindFlex: "flex", kindGrid: "grid", kindTableWrapper: "table-wrapper", kindTable: "table", kindRowGroup: "table-row-group",
	kindRow: "table-row", kindCell: "table-cell", kindColGroup: "table-column-group", kindCol: "table-column", kindMarker: "marker",
}

var inspectPaintNames = [...]string{
	dCanvas: "canvas-background", dBox: "box", dInlineBox: "inline-box", dText: "text", dReplaced: "replaced", dOutline: "outline",
	dTableBorders: "table-borders", dScrollbars: "scrollbars", dPush: "push", dPop: "pop", dHit: "hit-test",
}

func (r *InspectRow) note(s string) {
	if r.Detail != "" {
		r.Detail += " · "
	}
	r.Detail += s
}

// Link text to its parent element, without reading any text, form values,
// resource contents or subdocument trees.
func (t *Tree) inspectBoxInfo(r *InspectRow, b *Box) {
	if b == nil {
		return
	}
	r.Anonymous = b.anon || b.Node == nil
	if b.pseudo != css.PseudoNone {
		r.note(b.pseudo.String())
	}
	n := b.Node
	if n != nil && n.Type == dom.TextNode {
		n = n.Parent
	}
	if n != nil && n.Type == dom.ElementNode && n.OwnerDocument == t.doc {
		r.Node = n
	}
}

func (r *InspectRow) inspectClips(c *clipNode) {
	for ; c != nil; c = c.parent {
		if len(r.Clips) == inspectMaxClips {
			r.note("clips…")
			break
		}
		if !finiteRect(c.rect) {
			break
		}
		kind := "clip"
		switch {
		case c.path != nil || c.role == clipRolePath:
			kind = "clip-path"
		case c.role == clipRoleOverflow:
			kind = "overflow"
		}
		if c.radii != (gfx.CornerRadii{}) {
			kind += " rounded"
		}
		r.Clips = append(r.Clips, InspectClip{Kind: kind, Rect: c.rect})
	}
}

// InspectPaint returns the commands actually recorded in paint order.
// A lazy display list remains pending until normal painting builds it.
func (t *Tree) InspectPaint(offset, limit int) InspectPage {
	return t.inspectPaint(offset, limit, nil)
}

// InspectPaintFor selects the first command for node.
func (t *Tree) InspectPaintFor(node *dom.Node, limit int) InspectPage {
	return t.inspectPaint(0, limit, node)
}

func (t *Tree) inspectPaint(offset, limit int, node *dom.Node) (p InspectPage) {
	if t == nil || t.consumed || t.dlLazy || t.dl == nil {
		p.Pending = true
		return
	}
	items := t.dl.items
	p.Total, p.Limited = min(len(items), inspectMaxItems), len(items) > inspectMaxItems
	if node != nil && node.OwnerDocument == t.doc {
		for i := range p.Total {
			it := &items[i]
			if it.box != nil && it.box.Node == node {
				p.Match = i + 1
				break
			}
		}
	}
	p.window(offset, limit)
	var plan *layerPlan
	if t.split.gen != 0 && t.split.gen == t.dl.gen && t.split.ok && t.split.plan != nil && t.split.plan.ok {
		plan = t.split.plan
		p.Layers = len(plan.layers)
	}
	// Only pushes and pops before the requested page need processing.
	var groups []int
	boxes := make([]*Box, 0, cap(p.Rows))
	ids := make(map[*Box]int, cap(p.Rows))
	for i := 0; i < p.Offset+cap(p.Rows); i++ {
		it := &items[i]
		if i >= p.Offset {
			r := InspectRow{ID: i + 1, Depth: len(groups), Kind: inspectPaintNames[it.kind], Rect: it.rect, HasRect: it.kind != dPop && finiteRect(it.rect)}
			box := it.box
			if len(groups) > 0 {
				r.Parent = groups[len(groups)-1]
				if it.kind == dPop {
					box = items[r.Parent-1].box
				}
			}
			t.inspectBoxInfo(&r, box)
			r.inspectClips(it.clip)
			r.inspectDraw(it)
			r.inspectEffects(it)
			if plan != nil {
				for l, mask := range plan.in {
					if i < len(mask) && mask[i] {
						r.Layer = l + 1
						layer := plan.layers[l]
						if layer.Viewport {
							r.note("viewport")
						} else {
							r.note("scroll")
						}
						if layer.Blend != gfx.SourceOver {
							r.note("layer=" + layer.Blend.String())
						}
						break
					}
				}
			}
			p.Rows = append(p.Rows, r)
			boxes = append(boxes, box)
			if box != nil {
				ids[box] = 0
			}
		}
		switch it.kind {
		case dPush:
			groups = append(groups, i+1)
		case dPop:
			if len(groups) > 0 {
				groups = groups[:len(groups)-1]
			}
		}
	}
	if len(ids) > 0 {
		t.inspectWalk(func(b *Box, id, _, _ int) {
			if _, ok := ids[b]; ok {
				ids[b] = id
			}
		})
		for i, b := range boxes {
			p.Rows[i].Other = ids[b]
		}
	}
	return
}

// Describe recorded paint inputs. The painter can still cull an item,
// apply a theme or draw a selection over it. Only use resolved numeric
// values and closed sets of labels. Never serialize text, fonts, URLs,
// an image layer or the contents of a replaced element.
func (r *InspectRow) inspectDraw(it *ditem) {
	b := it.box
	if b == nil || b.Style == nil {
		return
	}
	cs := b.Style
	switch it.kind {
	case dText:
		if it.fr != nil && it.fr.style != nil {
			cs = it.fr.style
		}
		if cs.Visibility != css.VisibilityVisible {
			r.note("hidden")
			return
		}
		c := cs.Color
		if !cs.WebkitTextFillColor.Current {
			c = cs.WebkitTextFillColor
		}
		r.note(fmt.Sprintf("%.5gpx %s", cs.FontSize, inspectColor(c)))
		if n := len(cs.TextShadow); n > 0 {
			r.note("text-shadow=" + strconv.Itoa(n))
		}
	case dCanvas:
		r.inspectBackground(cs)
	case dOutline:
		r.note(fmt.Sprintf("%.5gpx %s %s", cs.OutlineWidth, cs.OutlineStyle, inspectColor(cs.OutlineColor)))
	case dBox, dInlineBox:
		if !visible(b) {
			r.note("hidden")
			return
		}
		if b.kind == kindTableWrapper {
			return
		}
		if it.opacity != -1 { // root/body background may have moved to the canvas
			r.inspectBackground(cs)
		}
		if b.kind == kindCol || b.kind == kindColGroup || b.kind == kindRow || b.kind == kindRowGroup {
			return
		}
		if n := len(cs.BoxShadow); n > 0 {
			r.note("box-shadow=" + strconv.Itoa(n))
		}
		if b.collapsedBorder || b.kind == kindTable && cs.BorderCollapse == css.BorderCollapseCollapse {
			return // separate dTableBorders command
		}
		if cs.BorderImageSource != nil {
			r.note("border-image")
		}
		bw := b.border
		if fr := it.fr; it.kind == dInlineBox && fr != nil {
			left, right := fr.startEdge, fr.endEdge
			if cs.Direction == css.DirectionRtl {
				left, right = right, left
			}
			if !left {
				bw.Left = 0
			}
			if !right {
				bw.Right = 0
			}
		}
		if bw.Top == bw.Right && bw.Top == bw.Bottom && bw.Top == bw.Left &&
			cs.BorderTop() == cs.BorderRight() && cs.BorderTop() == cs.BorderBottom() && cs.BorderTop() == cs.BorderLeft() {
			if bw.Top > 0 {
				r.note(fmt.Sprintf("border=%.5gpx %s %s", bw.Top, cs.BorderTopStyle, inspectColor(cs.BorderTopColor)))
			}
		} else if bw.Top > 0 || bw.Right > 0 || bw.Bottom > 0 || bw.Left > 0 {
			r.note(fmt.Sprintf("border-width=%.5g %.5g %.5g %.5g", bw.Top, bw.Right, bw.Bottom, bw.Left))
		}
	}
}

func inspectColor(c css.Color) string {
	if c.A == 255 {
		return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
	}
	return fmt.Sprintf("#%02x%02x%02x%02x", c.R, c.G, c.B, c.A)
}

func (r *InspectRow) inspectBackground(cs *css.ComputedStyle) {
	if !cs.BackgroundColor.IsTransparent() {
		r.note("background=" + inspectColor(cs.BackgroundColor))
	}
	var layers []string
	for i, img := range cs.BackgroundImage {
		if i >= 4 {
			layers = append(layers, "…")
			break
		}
		switch img.(type) {
		case nil:
			continue
		case *css.LinearGradient:
			layers = append(layers, "linear-gradient")
		case *css.RadialGradient:
			layers = append(layers, "radial-gradient")
		case *css.ConicGradient:
			layers = append(layers, "conic-gradient")
		default:
			layers = append(layers, "image")
		}
	}
	if len(layers) > 0 {
		r.note("layers=" + strings.Join(layers, ", "))
	}
}

func (r *InspectRow) inspectEffects(it *ditem) {
	if it.kind == dPush {
		r.note("opacity=" + strconv.FormatFloat(it.opacity, 'g', 5, 64))
		if it.blend != 0 {
			r.note("blend=" + gfx.CompositeOp(it.blend).String())
		}
		if it.mask {
			r.note("mask")
		}
		if len(it.filters) > 0 {
			r.note("filter=" + inspectFilters(it.filters))
		}
		if itemBackdrop(it) {
			r.note("backdrop-filter=" + inspectFilters(it.box.Style.BackdropFilter))
		}
	}
	if it.hit {
		r.note("hit-test")
	}
	if s := it.sp; s != nil {
		switch s.kind {
		case spTransform:
			m := s.m
			r.note(fmt.Sprintf("matrix(%.4g %.4g %.4g %.4g %.4g %.4g)", m.A, m.B, m.C, m.D, m.E, m.F))
		case spScroll:
			r.note("scroll-offset")
		case spFixed, spFixedX, spFixedY:
			r.note("fixed")
		case spSticky:
			r.note("sticky")
		}
	}
}

func inspectFilters(fs []css.FilterFunc) string {
	var names []string
	for i, f := range fs {
		if i == 4 {
			names = append(names, "…")
			break
		}
		if f.Kind == css.FilterURL {
			names = append(names, "url(…)")
		} else {
			names = append(names, f.String())
		}
	}
	return strings.Join(names, " ")
}
