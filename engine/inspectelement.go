package engine

import (
	"math"
	"net/url"
	"strings"
	"time"

	"browser/dom"
	"browser/gfx"
	"browser/internal/geom"
	"browser/internal/i18n"
)

// A textarea on the element view edits the style attribute on trusted
// input. It uses the same activation and input-delay checks as submit.
// Serialize edits on the target loop so rapid typing cannot reorder them.
const inspectInlineMax = 16 << 10

// Only the inspector loop accesses drafts. The inspected page posts
// its acknowledgement back to that loop.
type inspectDraft struct {
	ref, src string
	applied  bool
}

func (st *inspectDoc) keepInspectDraft(ref string) {
	if st.draft != nil && st.draft.ref != ref {
		st.draft = nil
	}
}

func (ds *docState) finishInspectDraft(draft *inspectDraft) {
	n := ds.doc.GetElementByID("inline-" + draft.ref)
	if n == nil || n.Value() != draft.src {
		return
	} // another input is queued
	// Let subsequent changes to the page's style flow through the
	// textarea's default value again. An unchanged value keeps the caret.
	n.ResetFormControl()
	if ds.in.editNode == n {
		ds.syncEdit(n)
		ds.in.focusValue = n.Value()
	}
}

func (p *Page) inspectInline(st *inspectDoc, tgt InspectTarget, q url.Values) string {
	if st == nil || tgt == nil || inspectViewName(q) != "element" || !q.Has("css") {
		return ""
	}
	e := st.snap.El
	if e == nil || e.ReadOnly || e.Ref != q.Get("el") || e.Ref != q.Get("ref") || e.page != tgt.Page() {
		return ""
	}
	src := strings.ReplaceAll(q.Get("css"), "\r\n", "\n")
	if len(src) > inspectInlineMax || inspectText(src, inspectInlineMax) != src {
		return i18n.T("inspectpage.read_only", "This style is too long or contains unsupported characters.")
	}
	p.inspectApplyInline(st, e, src, false)
	return ""
}

func (p *Page) inspectApplyInline(st *inspectDoc, e *inspectElem, src string, toggle bool) {
	tp, ref, ds := e.page, e.Ref, p.cur
	gen, visits := st.snap.gen, st.snap.inspectEpoch
	draft := &inspectDraft{ref: ref, src: src}
	until := time.Now().Add(inspectSnapTimeout)
	if tp.post("internal-page", func() {
		defer ds.post("internal-page", func() {
			if ds.channelOK() && ds.ipage.insp == st && st.draft == draft {
				view := ds.inspectView()
				if inspectViewName(view) != "element" || view.Get("el") != ref {
					st.draft = nil
					return
				}
				draft.applied = true
				ds.inspectSnapshot(true)
			}
		})
		if time.Now().After(until) || tp.cur == nil || tp.cur.gen != gen || tp.inspectEpoch.Load() != visits || agentInternal(tp.cur) {
			return
		}
		d := &Doc{ds: tp.cur}
		n, err := d.AgentResolve(ref)
		if err != nil || n == nil || n.Type != dom.ElementNode || n.GetAttr("style") == src {
			return
		}
		// Toggling a declaration must not overwrite edits made after the
		// inspector snapshot. Direct textarea edits are serialized instead.
		if toggle && n.GetAttr("style") != e.Inline {
			return
		}
		if src == "" {
			n.RemoveAttribute("style")
		} else {
			n.SetAttribute("style", src)
		}
	}) {
		st.draft = draft
	}
}

// inspectMark is shared as an immutable token between the two loops.
// A late leave from another inspector must not clear a newer highlight.
type inspectMark struct {
	page   *Page
	ref    string
	layout bool
}

func (ds *docState) inspectHover(target *dom.Node) {
	if ds.p.hidden || !target.IsHTMLElement("button") {
		return
	}
	st := ds.ipage.insp
	tgt := ds.p.inspectTarget(ds.inspectView())
	ref := target.GetAttr("value")
	if tgt == nil || !st.snap.Answered || st.snap.page == nil || st.snap.page != tgt.Page() || st.snap.Internal || !inspectRefOK(ref) {
		return
	}
	switch target.GetAttr("name") {
	case "el":
		if st.snap.El == nil || st.snap.El.page != st.snap.page {
			return
		}
	case "pick":
		if st.snap.Engine == nil || !st.snap.Engine.Tree.contains(ref) {
			return
		}
	default:
		return
	}
	ds.clearInspectHover()
	gen := st.snap.gen
	m := &inspectMark{page: st.snap.page, ref: ref, layout: target.HasAttribute("data-layout")}
	st.mark = m
	m.page.post("internal-page", func() {
		if cur := m.page.cur; cur != nil && cur.gen == gen && !agentInternal(cur) {
			cur.inspectMark = m
			m.page.dirty = true
		}
	})
}

func (ds *docState) clearInspectHover() {
	if ds.ipage == nil || ds.ipage.insp == nil || ds.ipage.insp.mark == nil {
		return
	}
	m := ds.ipage.insp.mark
	ds.ipage.insp.mark = nil
	m.page.post("internal-page", func() {
		if cur := m.page.cur; cur != nil && cur.inspectMark == m {
			cur.inspectMark = nil
			m.page.dirty = true
		}
	})
}

// Resolve against the current tree on each paint so the overlay follows
// layout changes. Frame-local boxes are clipped to each frame on the way
// up to the top document. No DOM nodes are retained across navigations.
func (ds *docState) inspectMarkRect() geom.Rect {
	doc, n := ds.inspectMarkTarget()
	return ds.inspectBox(doc, n)
}

func (ds *docState) inspectMarkTarget() (*docState, *dom.Node) {
	if ds.inspectMark == nil {
		return nil, nil
	}
	d := &Doc{ds: ds}
	n, err := d.AgentResolve(ds.inspectMark.ref)
	if err != nil {
		return nil, nil
	}
	return d.agentDocOf(n), n
}

func (ds *docState) inspectBox(doc *docState, n *dom.Node) geom.Rect {
	if doc == nil || doc.tree == nil {
		return geom.Rect{}
	}
	r, ok := doc.tree.BorderBox(n)
	if !ok {
		return geom.Rect{}
	}
	for i := 0; doc != ds && i < 64; i++ {
		if doc.parent == nil || doc.frameEl == nil {
			return geom.Rect{}
		}
		fr, ok := doc.parent.frameContentRect(doc.frameEl)
		if !ok {
			return geom.Rect{}
		}
		r = r.Translate(fr.Min.X-doc.scrollX, fr.Min.Y-doc.scrollY).Intersect(fr)
		doc = doc.parent
	}
	if doc != ds || !finiteRectE(r) {
		return geom.Rect{}
	}
	return r
}

func (ds *docState) paintInspectMark(c *gfx.Canvas) {
	doc, n := ds.inspectMarkTarget()
	if r := ds.inspectBox(doc, n); !r.Empty() {
		if ds.inspectMark.layout {
			c.FillRect(r, gfx.SolidRGBA(168, 72, 223, 56))
			ds.inspectItemRects(doc, n, r, func(item geom.Rect) {
				c.FillRect(item, gfx.SolidRGBA(0, 164, 151, 78))
				c.StrokeRect(item, gfx.StrokeStyle{Width: 1}, gfx.SolidRGBA(0, 115, 110, 220))
			})
		} else {
			c.FillRect(r, gfx.SolidRGBA(44, 140, 246, 64))
		}
		c.StrokeRect(r, gfx.StrokeStyle{Width: 1}, gfx.SolidRGBA(30, 104, 214, 240))
	}
}

// Use the same item rectangles to paint and to track changes beneath a
// stationary highlight, such as a flex child moving within its container.
func (ds *docState) inspectItemRects(doc *docState, n *dom.Node, r geom.Rect, visit func(geom.Rect)) {
	count := 0
	for child := range dom.FlatTreeChildren(n) {
		count++
		if count > 256 {
			break
		}
		if child.Type != dom.ElementNode {
			continue
		}
		item := ds.inspectBox(doc, child).Intersect(r)
		if !item.Empty() {
			visit(item)
		}
	}
}

func (ds *docState) inspectItemSignature() uint64 {
	if ds.inspectMark == nil || !ds.inspectMark.layout {
		return 0
	}
	doc, n := ds.inspectMarkTarget()
	r := ds.inspectBox(doc, n)
	if r.Empty() {
		return 0
	}
	h := newFNV()
	ds.inspectItemRects(doc, n, r, func(item geom.Rect) {
		h.int(int64(math.Float64bits(item.Min.X)))
		h.int(int64(math.Float64bits(item.Min.Y)))
		h.int(int64(math.Float64bits(item.Max.X)))
		h.int(int64(math.Float64bits(item.Max.Y)))
	})
	return h.sum
}
