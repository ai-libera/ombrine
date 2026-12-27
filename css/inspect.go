package css

import "reflect"

// InspectRule describes a matching author rule. Declarations are read-only.
type InspectRule struct {
	Selector     string
	Specificity  Specificity
	Declarations []Declaration
	// Source identifies the full rule, including other selectors of a
	// group. Use for identity only on the owning document's loop.
	Source *StyleRule
}

// InspectRules uses the cascade's own rule matching, including active media,
// scopes, container queries and shadow trees. Report the most specific
// matching selector of each rule, strongest normal precedence first.
func (e *Engine) InspectRules(el Element, limit int) (rules []InspectRule, limited bool) {
	e.ensureIndex()
	matches := e.collect(el, PseudoNone)
	defer e.putMatched(matches)
	sortEntries(matches)
	seen := map[declSource]bool{}
	// Re-parsing compact declarations is bounded separately from rule count.
	budget := 64 << 10
	for i := len(matches) - 1; i >= 0; i-- {
		ent := matches[i].ent
		if ent.origin != OriginAuthor || ent.source == nil || seen[ent.source] {
			continue
		}
		if len(seen) >= limit {
			return rules, true
		}
		seen[ent.source] = true
		var size int
		switch r := ent.source.(type) {
		case *StyleRule:
			size = len(r.lazy.src)
		case *NestedDeclarationsRule:
			size = len(r.lazy.src)
		}
		if size > budget {
			limited = true
			continue
		}
		budget -= size
		source, _ := ent.source.(*StyleRule)
		rules = append(rules, InspectRule{ent.sel.String(), ent.sel.Specificity, ent.source.Declarations(), source})
	}
	return rules, limited
}

// InspectRuleBody holds a declaration block and the unchanged source on
// either side, including the braces. All three are slices of one sheet.
type InspectRuleBody struct{ Before, Text, After string }

// Compare the live CSSOM with a bounded parse of the owner's text. Rule
// lists and media conditions can change independently of the text. Match
// compact declaration runs without serializing arbitrary live CSSOM values.
func inspectSameRules(live, fresh []Rule) bool {
	if len(live) != len(fresh) {
		return false
	}
	for i, raw := range fresh {
		switch b := raw.(type) {
		case *StyleRule:
			a, ok := live[i].(*StyleRule)
			if !ok || len(a.Rules) != 0 || len(b.Rules) != 0 || a.SelectorText != b.SelectorText ||
				a.NumDeclarations() != b.NumDeclarations() || a.lazy.src != b.lazy.src ||
				a.NumDeclarations() != 0 && a.lazy.src == "" {
				return false
			}
		case *MediaRule:
			a, ok := live[i].(*MediaRule)
			if !ok || !reflect.DeepEqual(a.Media, b.Media) || !inspectSameRules(a.Rules, b.Rules) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// InspectRuleBodies returns one entry per top-level rule of a small sheet.
// Media blocks are preserved but not editable (zero entry). Return nil
// when the source is unsupported or differs from the live CSSOM.
func (s *Stylesheet) InspectRuleBodies(src string) []InspectRuleBody {
	if s == nil || s.Disabled || s.Origin != OriginAuthor || s.Errors != 0 ||
		len(src) > 16<<10 || len(s.Rules) == 0 || len(s.Rules) > 128 {
		return nil
	}
	fresh := ParseStylesheet(src, s.BaseURL, OriginAuthor)
	if fresh.Errors != 0 || !inspectSameRules(s.Rules, fresh.Rules) {
		return nil
	}
	t := NewTokenizer(src)
	if string(t.in) != src {
		return nil // preprocessing would change the original source
	}
	// The tokenizer consumes comments and strings as units. Its positions
	// count runes, but the result slices the original bytes.
	offsets := make([]int, 0, len(t.in)+1)
	for i := range src {
		offsets = append(offsets, i)
	}
	offsets = append(offsets, len(src))
	var out []InspectRuleBody
	var stack []TokenType
	start := 0
	for {
		switch tok := t.Next(); tok.Type {
		case EOFToken:
			if len(stack) != 0 || len(out) != len(s.Rules) {
				return nil
			}
			return out
		case BadStringToken, BadURLToken:
			return nil
		case LeftParenToken, FunctionToken, LeftBracketToken, LeftBraceToken:
			if len(stack) == 0 && tok.Type == LeftBraceToken {
				start = offsets[t.pos]
			}
			stack = append(stack, mirror(tok.Type))
		case RightParenToken, RightBracketToken, RightBraceToken:
			if len(stack) == 0 || stack[len(stack)-1] != tok.Type {
				return nil
			}
			stack = stack[:len(stack)-1]
			if len(stack) == 0 && tok.Type == RightBraceToken {
				if len(out) >= len(s.Rules) {
					return nil
				}
				end := offsets[t.pos-1]
				var block InspectRuleBody
				if _, ok := s.Rules[len(out)].(*StyleRule); ok {
					block = InspectRuleBody{src[:start], src[start:end], src[end:]}
				}
				out = append(out, block)
			}
		}
	}
}

// DeclarationSegments splits an inline style at top-level semicolons.
// The tokenizer handles embedded semicolons in strings, comments and URLs.
// Joining the segments with ";" reproduces the preprocessed source exactly.
func DeclarationSegments(src string) []string {
	t := NewTokenizer(src)
	var parts []string
	var stack []TokenType
	start := 0
	for {
		tok := t.Next()
		switch tok.Type {
		case EOFToken:
			return append(parts, string(t.in[start:]))
		case LeftParenToken, FunctionToken, LeftBracketToken, LeftBraceToken:
			stack = append(stack, mirror(tok.Type))
		case SemicolonToken:
			if len(stack) == 0 {
				parts = append(parts, string(t.in[start:t.pos-1]))
				start = t.pos
			}
		default:
			if len(stack) > 0 && stack[len(stack)-1] == tok.Type {
				stack = stack[:len(stack)-1]
			}
		}
	}
}
