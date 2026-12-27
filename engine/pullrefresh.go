package engine

import (
	"strings"

	"browser/css"
	"browser/dom"
)

// Use the touchstart hit and the compositor offset synchronized before
// the input task. A drag that reaches the top later stays a normal pan.
func (ds *docState) canPullRefresh(target *dom.Node) bool {
	if ds.scrollY != 0 || ds.pdf != nil || ds.doc.TopModalDialog() != nil || editingHost(target) != nil {
		return false
	}
	// Leave POST receipts and their resubmission prompt to explicit reloads.
	p := ds.p
	if p.histIdx < 0 || p.histIdx >= len(p.hist) || p.hist[p.histIdx].method == "POST" {
		return false
	}
	t := ds.layoutTree()
	if t == nil || ds.res == nil {
		return false
	}
	root, body := ds.doc.DocumentElement(), ds.doc.Body()
	for _, n := range []*dom.Node{root, body} {
		if n != nil {
			if cs := ds.res.Style(n); cs != nil && cs.OverscrollBehaviorY != css.OverscrollBehaviorAuto {
				return false
			}
		}
	}
	// Mirror scrollBy's chaining rules, failing closed on extreme depth.
	for depth, n := 0, target; n != nil && depth < 1000; depth, n = depth+1, n.FlatTreeParent() {
		if n.Type != dom.ElementNode {
			continue
		}
		if isTextControl(n) || n.IsHTMLElement("select") || n.IsHTMLElement("iframe") {
			return false
		}
		// The pan mask combines both vertical directions and may miss
		// hosts and slots. Check the flat chain for downward pulls.
		cs := ds.res.Style(n)
		if cs != nil && !allowsPullDown(cs.TouchAction) {
			return false
		}
		if n == root {
			return true
		}
		if t.IsScrollContainer(n) {
			_, y := t.ScrollPosition(n)
			if cs == nil || cs.OverscrollBehaviorY != css.OverscrollBehaviorAuto || y > 0 && scrollableStyle(cs.OverflowY) {
				return false
			}
		}
	}
	return false
}

func allowsPullDown(action css.TouchActions) bool {
	// Even a full set of directional and zoom keywords fits in 64 bytes.
	// A downward finger drag scrolls the viewport up (Pointer Events §9.3).
	if len(action) > 64 || strings.Contains(string(action), "pan-down") {
		return false
	}
	return parseTouchAction(action)&TouchPanY != 0
}
