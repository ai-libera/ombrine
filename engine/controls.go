package engine

import (
	"strings"

	"browser/dom"
	"browser/platform"
)

// Use the top-level site's choice, including for embedded editors.
func (ds *docState) protectControls() bool {
	p := ds.p
	if p.cur == nil || !ds.current() {
		return false
	}
	prof := p.cfg.Profile
	return prof != nil && prof.Prefs() != nil && prof.Prefs().For(p.cur.url).ProtectControls
}

// Only platform input enters here. In particular a dispatched KeyboardEvent
// never reaches these shortcuts, even during transient activation.
func (ds *docState) controlShortcut(k platform.KeyEvent, target *dom.Node) bool {
	if !k.Mods.Shift() {
		return false
	}
	switch {
	case !k.Mods.Ctrl() && !k.Mods.Meta() && !k.Mods.Alt() && (k.Key == "F10" || k.Key == "ContextMenu"):
		if k.Down && !k.Repeat {
			ds.showContextMenu(target, true)
		}
	case ds.p.accel(k.Mods) && strings.EqualFold(k.Key, "k"):
		if k.Down {
			ds.p.cur.allowSelection = true
		}
	default:
		return false
	}
	return true
}

// Sample the painted hit targets in all four possible opening directions.
// A fixed grid bounds work even on pages with very large layout trees.
func (ds *docState) menuHits(d *MouseDetail) [25]*dom.Node {
	var hits [25]*dom.Node
	if t := ds.layoutTree(); t != nil {
		offsets := [...]float64{-40, -8, 0, 8, 40}
		for i, dx := range offsets {
			for j, dy := range offsets {
				n, _ := ds.hitNode(t, d.ClientX+dx, d.ClientY+dy)
				// A new hit can be at the transparent start of a fade.
				hits[i*len(offsets)+j] = n
			}
		}
	}
	return hits
}

func (ds *docState) menuCaptured() bool {
	if ds.p.plat.fsEl != nil || ds.in.captureTarget != nil || ds.in.pendingCapture != nil {
		return true
	}
	for _, pt := range ds.p.tch.pts {
		if pt.ds == ds && pt.explicitCapture && pt.pendCap != nil {
			return true
		}
	}
	return false
}

// Called only by native right clicks and long presses. Keep the decision
// on the page loop so touch callers receive one answer, even on navigation.
func (ds *docState) userMenu(target *dom.Node, d *MouseDetail, appGesture bool) bool {
	if d.Shift {
		return ds.current()
	}
	recoverMenu := !appGesture && !target.IsHTMLElement("canvas") && ds.protectControls() && !ds.menuCaptured()
	var before [25]*dom.Node
	if recoverMenu {
		before = ds.menuHits(d)
	}
	if ds.fireMouse(target, "contextmenu", true, true, d, nil) {
		return ds.current()
	}
	if !recoverMenu || !ds.current() || ds.menuCaptured() {
		return false
	}
	// Give promise jobs and the next animation frame a chance to show
	// the site's menu. No timers or references survive the gesture.
	ds.checkpoint()
	if !ds.current() || !ds.p.maybeRender(true) || !ds.current() || ds.menuCaptured() || !target.IsConnected() {
		return false
	}
	for i, n := range ds.menuHits(d) {
		if n != before[i] {
			return false
		}
	}
	return ds.current()
}

// AllowSelection overrides selection restrictions until the next document.
func (p *Page) AllowSelection() {
	p.post("user-interaction", func() {
		if p.cur != nil {
			p.cur.allowSelection = true
		}
	})
}
