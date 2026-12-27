package engine

// SelectInspectedElement selects ref in an already open inspector. The
// browser supplies the page and commit generation that produced the
// context menu reference. Keep the inspector document and its sessions.
func (p *Page) SelectInspectedElement(id string, target *Page, generation uint64, ref string) {
	if target == nil || !inspectRefOK(ref) {
		return
	}
	p.post("internal-page", func() {
		st := p.inspectState()
		if st == nil || target.AgentGeneration() != generation {
			return
		}
		ds := p.cur
		q := ds.inspectView()
		if q.Get("tab") != id {
			return
		}
		tgt := p.inspectTarget(q)
		if tgt == nil || tgt.Page() != target {
			return
		}
		// References are resolved on the target loop against its current
		// document. Their IDs are never reused after a commit.
		q.Set("view", "element")
		q.Set("el", ref)
		q.Del("req")
		q.Del("tool")
		ds.clearInspectHover()
		st.syncInspectView(q)
		ds.ipageReplaceURL(inspectURL(q))
		ds.inspectRender(true)
		ds.inspectSnapshot(true)
	})
}
