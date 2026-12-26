package engine

// Reload policy for per-site / global setting changes (GPU WebGL,
// JavaScript per-site toggle):
//
// A page whose policy changed is reloaded automatically only when it
// has no unsaved user state: no text the user typed or edited in a form
// field or contenteditable since load, no beforeunload handler that
// could prompt (in the top-level document or any child frame with sticky
// user activation and not sandboxed without allow-modals), and not a
// POST response that would ask to resubmit. Otherwise the page stays in
// place and the engine notifies the UI through Config.OnReloadNotice so
// the browser can show a reload infobar with a "Reload" button.

// ReloadNoticeReason identifies the setting change that needs a reload.
type ReloadNoticeReason string

const (
	ReloadReasonGPU ReloadNoticeReason = "gpu"
	ReloadReasonJS  ReloadNoticeReason = "js"
)

// ReloadNotice reports whether the page's current document needs a
// reload to apply a setting change (Config.OnReloadNotice). When Needed
// is false, the notice for Reason (or every reason when Reason == "")
// no longer applies and should be hidden.
type ReloadNotice struct {
	Reason ReloadNoticeReason
	Site   string
	Needed bool
}

// pageReloadNotice tracks active reload notices for Page.cur (loop
// goroutine).
type pageReloadNotice struct {
	active map[ReloadNoticeReason]bool
}

// hasUnsavedState reports whether the current document or any of its
// frames has unsaved user state that an automatic setting reload must
// not discard (loop goroutine).
func (p *Page) hasUnsavedState() bool {
	top := p.cur
	if top == nil || top.unloaded {
		return false
	}
	if p.histIdx >= 0 && p.histIdx < len(p.hist) && p.hist[p.histIdx].method == "POST" && !top.viewSource {
		return true
	}
	for _, d := range p.allDocs() {
		if d.unloaded {
			continue
		}
		if d.userEdited {
			return true
		}
		if d.stickyActivation && (!d.sandbox.on || d.sandbox.modals) {
			if bw, ok := d.win.(interface{ HasBeforeUnloadHandler() bool }); ok && bw.HasBeforeUnloadHandler() {
				return true
			}
		}
	}
	return false
}

// notifyReloadNotice updates the page's active reload notice state and
// informs Config.OnReloadNotice (loop goroutine).
func (p *Page) notifyReloadNotice(reason ReloadNoticeReason, needed bool) {
	site := ""
	if p.cur != nil {
		site = p.cur.jsSite
	}
	if needed {
		if p.rnotice.active == nil {
			p.rnotice.active = map[ReloadNoticeReason]bool{}
		}
		p.rnotice.active[reason] = true
		if fn := p.cfg.OnReloadNotice; fn != nil {
			p.safely("reload notice", func() { fn(ReloadNotice{Reason: reason, Site: site, Needed: true}) })
		}
		return
	}
	if reason == "" {
		if len(p.rnotice.active) == 0 {
			return
		}
		clear(p.rnotice.active)
		if fn := p.cfg.OnReloadNotice; fn != nil {
			p.safely("reload notice", func() { fn(ReloadNotice{Needed: false}) })
		}
		return
	}
	if !p.rnotice.active[reason] {
		return
	}
	delete(p.rnotice.active, reason)
	if fn := p.cfg.OnReloadNotice; fn != nil {
		p.safely("reload notice", func() { fn(ReloadNotice{Reason: reason, Site: site, Needed: false}) })
	}
}

// clearReloadNotices dismisses every active reload notice when a new
// document is installed (nav.go install).
func (p *Page) clearReloadNotices() { p.notifyReloadNotice("", false) }

// ReloadForSetting reloads the page so a setting change (such as the
// JavaScript per-site toggle) takes effect, unless the page has unsaved
// user state, in which case it leaves the page alone and asks the UI to
// show a reload notice (Config.OnReloadNotice). Goroutine-safe.
func (p *Page) ReloadForSetting(reason ReloadNoticeReason) {
	p.post("navigation", func() { p.reloadForSetting(reason) })
}

func (p *Page) reloadForSetting(reason ReloadNoticeReason) {
	if p.cur == nil || p.cur.unloaded {
		return
	}
	if reason == ReloadReasonJS && p.cur.jsKnown && p.cur.jsTier == p.siteSettings(p.cur.url, nil).JSTier {
		// Reverted back to the tier the running document was built with.
		p.notifyReloadNotice(ReloadReasonJS, false)
		return
	}
	if p.hasUnsavedState() {
		p.notifyReloadNotice(reason, true)
		return
	}
	p.notifyReloadNotice(reason, false)
	p.reload()
}
