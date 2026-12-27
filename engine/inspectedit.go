package engine

import (
	"net/url"
	"strconv"
	"strings"
	"time"
	"weak"

	"browser/css"
	"browser/dom"
	"browser/internal/csp"
	"browser/internal/i18n"
	"browser/style"
)

// The inspector receives source text and identity tokens only. Never
// dereference a sheet or rule off the target loop. CSSOM edits replace
// rules without touching the <style> text, even when editing a sibling.
type inspectRuleTarget struct {
	ref, owner, media string
	sheet             weak.Pointer[css.Stylesheet]
	rule              weak.Pointer[css.StyleRule]
	index             int
	Selector          string
	block             css.InspectRuleBody
}

func (t *inspectRuleTarget) Body() string { return t.block.Text }

func inspectCanEditStyles(ds *docState) bool {
	return ds.parent == nil && ds.parseDone && !ds.parsing && !ds.unloading && !ds.unloaded &&
		ds.doc.IsHTML && ds.res != nil && !agentInternal(ds)
}

func inspectStyleText(n *dom.Node) *dom.Node {
	if !n.IsHTMLElement("style") || !n.IsConnected() || n.FirstChild == nil || n.FirstChild != n.LastChild ||
		n.FirstChild.Type != dom.TextNode || len(n.FirstChild.Data) > inspectInlineMax {
		return nil
	}
	return n.FirstChild
}

// Only the selected element's own matching rules in document <style>
// sheets are eligible. Match the exact rule, never selector text, a
// declaration slice (which can be lazy), or a position across sheets.
func inspectEditTargets(d *Doc, ref string, matched []css.InspectRule) map[*css.StyleRule]*inspectRuleTarget {
	want := make(map[*css.StyleRule]*inspectRuleTarget)
	for _, m := range matched {
		if m.Source != nil {
			want[m.Source] = nil
		}
	}
	ds := d.ds
	if len(want) == 0 || !inspectCanEditStyles(ds) {
		return nil
	}
	// Replacing style text reparses every rule against the current base.
	// Never silently rebase a sibling rule's relative URL.
	base := ds.doc.BaseURL().String()
	budget := 64 << 10
	for i, owner := range ds.res.SheetOwners() {
		if i >= 128 || budget <= 0 {
			break
		}
		if !owner.Inline || owner.Node.OwnerDocument != ds.doc || owner.Sheet.Disabled || len(owner.Sheet.Rules) > 128 ||
			owner.Sheet.BaseURL != base || len(owner.Node.GetAttr("media")) > 1024 {
			continue
		}
		text := inspectStyleText(owner.Node)
		if text == nil || len(text.Data) > budget {
			continue
		}
		var blocks []css.InspectRuleBody
		for index, raw := range owner.Sheet.Rules {
			r, _ := raw.(*css.StyleRule)
			if _, ok := want[r]; !ok {
				continue
			}
			if blocks == nil {
				budget -= len(text.Data)
				if inspectText(text.Data, inspectInlineMax) != text.Data {
					break
				}
				blocks = owner.Sheet.InspectRuleBodies(text.Data)
				if blocks == nil {
					break
				}
			}
			if len(r.SelectorText) > 512 || inspectText(r.SelectorText, 512) != r.SelectorText {
				continue
			}
			want[r] = &inspectRuleTarget{ref: ref, owner: d.AgentRef(owner.Node), sheet: weak.Make(owner.Sheet), rule: weak.Make(r),
				media: owner.Node.GetAttr("media"), index: index, Selector: r.SelectorText, block: blocks[index]}
		}
	}
	return want
}

func inspectOwnedSheet(ds *docState, owner *dom.Node) *css.Stylesheet {
	for _, o := range ds.res.SheetOwners() {
		if o.Inline && o.Node == owner {
			return o.Sheet
		}
	}
	return nil
}

// apply runs entirely on the target loop. Undo has the same checks, but
// the previous edit might have removed all declarations from the rule.
func (t *inspectRuleTarget) apply(d *Doc, body string, undo bool) (*inspectRuleTarget, string) {
	ds := d.ds
	n, err := d.AgentResolve(t.ref)
	if err != nil || !inspectCanEditStyles(ds) ||
		n == nil || n.OwnerDocument != ds.doc || n.Type != dom.ElementNode || !n.IsConnected() || n.ContainingShadowRoot() != nil {
		return nil, ""
	}
	owner, err := d.AgentResolve(t.owner)
	if err != nil || owner == nil || owner.OwnerDocument != ds.doc || owner.GetAttr("media") != t.media {
		return nil, ""
	}
	text := inspectStyleText(owner)
	if text == nil || text.Data != t.block.Before+t.block.Text+t.block.After {
		return nil, ""
	}
	s := inspectOwnedSheet(ds, owner)
	if s == nil || weak.Make(s) != t.sheet || s.BaseURL != ds.doc.BaseURL().String() ||
		t.index >= len(s.Rules) || s.InspectRuleBodies(text.Data) == nil {
		return nil, ""
	}
	rule, ok := s.Rules[t.index].(*css.StyleRule)
	if !ok || weak.Make(rule) != t.rule {
		return nil, ""
	}
	if !undo {
		rules, _ := ds.res.Engine.InspectRules(style.Element(n), 32)
		found := false
		for _, match := range rules {
			if match.Source == rule {
				found = true
				break
			}
		}
		if !found {
			return nil, ""
		}
	}
	next := t.block.Before + body + t.block.After
	if len(next) > inspectInlineMax || inspectText(next, inspectInlineMax) != next {
		return nil, i18n.T("inspectpage.read_only", "This style is too long or contains unsupported characters.")
	}
	// The new declaration text must consume exactly the same block.
	// An embedded closing brace, unclosed comment, nested rule or other
	// change of structure cannot reach a sibling, selector or @import.
	candidate := css.ParseStylesheet(next, s.BaseURL, css.OriginAuthor)
	blocks := candidate.InspectRuleBodies(next)
	if len(blocks) != len(s.Rules) || blocks[t.index].Before != t.block.Before || blocks[t.index].After != t.block.After ||
		blocks[t.index].Text != body || candidate.Rules[t.index].(*css.StyleRule).SelectorText != t.Selector {
		return nil, i18n.T("inspectedit.invalid", "Enter CSS declarations without the surrounding selector and braces.")
	}
	// Check the full candidate before mutating. A hash authorizing the
	// original style need not authorize an edit. Leave the live CSP
	// decision cache and reporting to the normal DOM mutation hooks.
	if !ds.cspList().CheckInline(csp.InlineStyle, cspNonce(owner), next).Allowed {
		return nil, i18n.T("inspectedit.policy", "The page’s content security policy blocks this change.")
	}
	text.SetData(next)
	updated := inspectOwnedSheet(ds, owner)
	if updated == nil || text.Data != next || len(updated.InspectRuleBodies(next)) != len(blocks) {
		return nil, ""
	}
	after := *t
	after.sheet, after.rule, after.block = weak.Make(updated), weak.Make(updated.Rules[t.index].(*css.StyleRule)), blocks[t.index]
	return &after, ""
}

// The inspector keeps one pending edit and one exact undo for this
// document. Posted forms carry the revision, never the owner's source.
type inspectRuleEditor struct {
	revision      uint64
	open, undo    *inspectRuleTarget
	before, draft string
	problem, ref  string
	busy          bool
}

func (s *inspectRuleEditor) signature(h *fnvHash) { h.int(int64(s.revision)) }

func inspectRuleStale() string {
	return i18n.T("inspectedit.stale", "The stylesheet changed or is no longer available.")
}

func (s *inspectRuleEditor) view(e *inspectElem) *inspectElem {
	out := *e
	v := &out.Rules
	v.Revision, v.Busy = s.revision, s.busy
	if s.open != nil && s.open.ref == e.Ref {
		v.Editing, v.Draft = s.open, s.draft
	}
	if s.undo != nil && s.undo.ref == e.Ref {
		v.Undo = s.undo.Selector
	}
	if s.ref == e.Ref {
		v.Problem = s.problem
	}
	return &out
}

func (p *Page) inspectEditRule(st *inspectDoc, tgt InspectTarget, q, view url.Values) string {
	input, single := q.Get("body"), len(q["body"]) == 1
	q.Del("body")
	s, e := &st.ruleEdit, st.snap.El
	visits := st.snap.inspectEpoch
	if s.busy || st.pause != nil || e == nil || !st.snap.currentDocument() || e.page != tgt.Page() || e.page.inspectEpoch.Load() != visits ||
		inspectViewName(view) != "element" || inspectViewName(q) != "element" || e.Ref != q.Get("el") || e.Ref != view.Get("el") || e.Ref != q.Get("ref") ||
		q.Get("document") != strconv.FormatUint(st.document, 10) || q.Get("revision") != strconv.FormatUint(s.revision, 10) {
		return ""
	}
	var target *inspectRuleTarget
	var body string
	cmd := q.Get("cmd")
	switch cmd {
	case "edit":
		idx, err := strconv.Atoi(q.Get("rule"))
		if err != nil || idx < 0 || idx >= len(e.Rules.Matched) || e.Rules.Matched[idx].Edit == nil {
			return ""
		}
		s.open = e.Rules.Matched[idx].Edit
		s.draft, s.problem = s.open.Body(), ""
		s.revision++
		return ""
	case "cancel":
		s.open, s.draft, s.problem = nil, "", ""
		s.revision++
		return ""
	case "apply":
		if !single {
			return ""
		}
		target, body = s.open, strings.ReplaceAll(input, "\r\n", "\n")
	case "undo":
		target, body = s.undo, s.before
	default:
		return ""
	}
	if target == nil || target.ref != e.Ref {
		return ""
	}
	if len(body) > inspectInlineMax || inspectText(body, inspectInlineMax) != body {
		return i18n.T("inspectpage.read_only", "This style is too long or contains unsupported characters.")
	}
	s.revision++
	s.ref, s.problem = e.Ref, ""
	if body == target.Body() {
		s.open, s.draft = nil, ""
		return ""
	}
	if cmd == "apply" {
		s.draft = body // retain the submitted text if validation fails
	}
	ds, tp, gen, doc, revision := p.cur, e.page, st.snap.gen, st.document, s.revision
	until := time.Now().Add(inspectSnapTimeout)
	s.busy = tp.post("internal-page", func() {
		var next *inspectRuleTarget
		var problem string
		if time.Now().Before(until) && tp.cur != nil && tp.cur.gen == gen && tp.inspectEpoch.Load() == visits &&
			tgt.Page() == tp && p.running.Load() == ds && !p.closing.Load() && !tp.closing.Load() {
			next, problem = target.apply(&Doc{ds: tp.cur}, body, cmd == "undo")
		}
		ds.post("internal-page", func() {
			if !ds.channelOK() || ds.ipage.insp != st || st.document != doc || revision != s.revision {
				return
			}
			s.busy = false
			s.revision++
			switch {
			case next != nil:
				s.open, s.undo, s.before, s.draft = nil, nil, "", ""
				if cmd == "apply" {
					s.undo, s.before = next, target.Body()
				}
			case problem != "":
				s.problem = problem
			default:
				s.problem = inspectRuleStale()
				s.open, s.draft = nil, ""
				if cmd == "undo" {
					s.undo, s.before = nil, ""
				}
			}
			ds.inspectSnapshot(true)
		})
	})
	if !s.busy {
		return inspectRuleStale()
	}
	return ""
}
