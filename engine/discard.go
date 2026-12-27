package engine

import "browser/dom"

// DiscardState belongs to one unloaded tab. It never enters SessionEntry.
type DiscardState struct {
	url        string
	x, y       float64
	ScrollOnly bool // private or opaque document
	history    any
	apply      func(*Doc)
}

// CaptureDiscard requires a settled GET document. Check child frames for
// protected edits, but never transfer their contents to a new document.
func (d *Doc) CaptureDiscard(private bool, safeFrame func(*dom.Document) bool) *DiscardState {
	ds := d.ds
	if !d.Loaded() || !ds.current() || ds.aborted || ds.viewSource || ds.archived() || ds.rd.req != nil {
		return nil
	}
	p := ds.p
	if p.nav != nil || p.loading || p.histIdx < 0 || p.histIdx >= len(p.hist) || p.hist[p.histIdx].docGen != ds.gen {
		return nil
	}
	// pushState can add a GET-looking entry to a POST document.
	for _, e := range p.hist {
		if e.docGen == ds.gen && e.method == "POST" {
			return nil
		}
	}
	frames := []*docState{ds}
	for i := 0; i < len(frames); i++ {
		for _, child := range frames[i].frames {
			if child == nil || safeFrame == nil || len(frames) >= 64 || !safeFrame(child.doc) {
				return nil
			}
			frames = append(frames, child)
		}
	}
	p.syncCompositorScroll()
	s := &DiscardState{url: d.URL(), x: ds.scrollX, y: ds.scrollY, ScrollOnly: private || p.cfg.Profile.Private() || ds.opaque}
	if !s.ScrollOnly && p.hist[p.histIdx].hasState {
		if w, ok := ds.win.(*webWindow); ok {
			s.history = w.DiscardHistory()
		}
	}
	return s
}

// RestoreDiscard binds state to this traversal only. A replacement
// navigation, even to the same URL, cannot consume it.
func (p *Page) RestoreDiscard(entries []SessionEntry, current int, s DiscardState, apply func(*Doc)) {
	if current < 0 || current >= len(entries) || entries[current].Post || entries[current].URL != s.url {
		entries, current = []SessionEntry{{URL: s.url}}, 0
	}
	s.apply = apply
	p.restoreHistory(entries, current, 0, 0, &s)
}

func (ds *docState) beginDiscardRestore(s *DiscardState, e *histEntry) {
	if s.url != ds.urlString() || ds.archived() || ds.viewSource {
		return
	}
	ds.restoreScroll = &[2]float64{s.x, s.y}
	if s.ScrollOnly || ds.opaque || ds.p.cfg.Profile.Private() {
		return
	}
	if w, ok := ds.win.(*webWindow); ok && s.history != nil {
		e.state, e.hasState = s.history, true
		w.RestoreDiscardHistory(s.history)
	}
	ds.discardApply = s.apply
}

// DiscardMedia returns a media resource and position without running script.
func (d *Doc) DiscardMedia(n *dom.Node) (string, float64) {
	if d.ds == nil || n == nil {
		return "", 0
	}
	if w, ok := d.ds.win.(*webWindow); ok {
		return w.DiscardMedia(n)
	}
	return "", 0
}

// RestoreDiscardMedia seeks only a matching resource still at its start.
func (d *Doc) RestoreDiscardMedia(n *dom.Node, src string, t float64) {
	if d.ds != nil {
		if w, ok := d.ds.win.(*webWindow); ok {
			w.RestoreDiscardMedia(n, src, t)
		}
	}
}
