package css

// Candidates live in bloomCache so a tree mutation or rule index rebuild
// drops them with the selector caches. Bound both the number of retained
// styles and the strings hashed on each probe.
const maxStyleCandidates = 32

type styleSubject struct {
	tag, namespace, class string
	inherited             *InheritedStyle
}

type styleCandidate struct {
	style  *ComputedStyle
	key    *matchKey
	custom *CustomProps
}

func sharingSubject(el Element, parent *ComputedStyle) (styleSubject, bool) {
	if _, ok := el.Attr("id"); ok {
		return styleSubject{}, false
	}
	if _, ok := el.Attr("style"); ok {
		return styleSubject{}, false
	}
	class, _ := el.Attr("class")
	s := styleSubject{el.LocalName(), el.Namespace(), class, parent.InheritedStyle}
	return s, len(s.tag) <= 128 && len(s.namespace) <= 128 && len(class) <= 512
}

func (e *Engine) rememberStyle(s styleSubject, cs *ComputedStyle) {
	m := e.bloom.candidates
	if m == nil {
		m = make(map[styleSubject]styleCandidate)
		e.bloom.candidates = m
	} else if len(m) >= maxStyleCandidates {
		clear(m)
	}
	m[s] = styleCandidate{cs, cs.mpc, cs.Custom}
}

// Selectors (including state, attribute and structural tests) have
// already run for this element. Compare the complete cascade inputs,
// including tree contexts, before skipping the cascade.
func (c styleCandidate) reuse(e *Engine, parent *ComputedStyle, ents []matched) *ComputedStyle {
	// KeepDeps can replace or transfer a key and RebaseCustom can
	// replace the custom set in place. Reject either change.
	if c.style == nil || c.style.mpc != c.key || c.style.Custom != c.custom ||
		!c.key.reusable(c.style, e, c.key.parent, nil, nil, ents) {
		return nil
	}
	// Cousins need equal reset values too (inherit, blockification).
	// Require shared large groups to avoid walking variable-length data.
	p := c.key.parent
	if p != parent && (p.Custom != parent.Custom || p.RareResetStyle != parent.RareResetStyle ||
		p.MiscResetStyle != parent.MiscResetStyle || p.BackgroundResetStyle != parent.BackgroundResetStyle ||
		p.BoxResetStyle != parent.BoxResetStyle || p.SpacingResetStyle != parent.SpacingResetStyle ||
		p.FlexResetStyle != parent.FlexResetStyle || p.BorderResetStyle != parent.BorderResetStyle ||
		len(p.Extra) != 0 || len(parent.Extra) != 0 ||
		DiffStyles(p, parent) != 0) {
		return nil
	}
	// Layout identifies elements by style pointer. Share the immutable
	// entry list and copy-on-write groups, keeping a private key per node.
	cs := c.style.CloneSharedRare()
	k := *c.key
	k.self = cs
	k.parent = parent
	cs.mpc = &k
	return cs
}
