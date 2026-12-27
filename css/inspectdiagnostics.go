package css

import (
	"strings"
	"unicode/utf8"
)

// InspectDiagnostics is a bounded compatibility report about the CSS
// supplied to the document. Issues describe the source, including fallback
// declarations and conditional branches, not necessarily the winning style.
type InspectDiagnostics struct {
	Issues                                      []InspectIssue
	Sheets, Rules, Declarations, Errors, Inline int
	Limited                                     bool

	parsedBytes int
	valueBytes  int
}

// InspectIssue.Kind is "at-rule", "property", "value" or "unimplemented".
// Strings are bounded but still page-controlled text; escape at display.
type InspectIssue struct {
	Kind, Source, Selector, Name, Value string
}

const (
	diagnosticSheets       = 64
	diagnosticRules        = 1024
	diagnosticDepth        = 16
	diagnosticDeclarations = 1536
	diagnosticIssues       = 96
	diagnosticBlockBytes   = 16 << 10
	diagnosticTotalBytes   = 128 << 10
	diagnosticValueBytes   = 4096
)

// InspectDiagnostics looks only at enabled document author sheets. The
// caller must authorize each sheet separately, including resolved imports.
// No index is built, queries evaluated, resources loaded or declaration
// caches filled. Errors counts the parser's recovered errors for inspected
// sheets, even when only some of their rules fit the budget.
func (e *Engine) InspectDiagnostics(allow func(*Stylesheet) bool) (d InspectDiagnostics) {
	if e == nil || allow == nil {
		return
	}
	w := diagnosticWalk{report: &d, allow: allow, seen: make(map[*Stylesheet]bool)}
	for i, s := range e.author {
		if i >= diagnosticSheets || d.full() {
			d.Limited = true
			break
		}
		w.sheet(s, 0)
	}
	return
}

type diagnosticWalk struct {
	report *InspectDiagnostics
	allow  func(*Stylesheet) bool
	seen   map[*Stylesheet]bool
}

func (w *diagnosticWalk) sheet(s *Stylesheet, depth int) {
	if s == nil || s.Origin != OriginAuthor || s.Disabled || w.seen[s] {
		return
	}
	d := w.report
	if len(w.seen) >= diagnosticSheets || depth > diagnosticDepth {
		d.Limited = true
		return
	}
	w.seen[s] = true
	if !w.allow(s) {
		return
	}
	d.Sheets++
	d.Errors += s.Errors
	w.rules(s.Rules, diagnosticText(s.BaseURL, 512), depth)
}

func (w *diagnosticWalk) rules(rules []Rule, source string, depth int) {
	d := w.report
	if depth > diagnosticDepth && len(rules) > 0 {
		d.Limited = true
		return
	}
	for _, rule := range rules {
		if d.full() {
			d.Limited = true
			return
		}
		d.Rules++
		switch r := rule.(type) {
		case *StyleRule:
			if d.canParse(r.lazy.src) {
				d.declarations(source, r.SelectorText, r.Declarations())
			}
			w.rules(r.Rules, source, depth+1)
		case *NestedDeclarationsRule:
			selector := ""
			if r.Parent != nil {
				selector = r.Parent.SelectorText
			}
			if d.canParse(r.lazy.src) {
				d.declarations(source, selector, r.Declarations())
			}
		case *ImportRule:
			w.sheet(r.Sheet, depth+1)
		case *UnknownAtRule:
			d.Issues = append(d.Issues, InspectIssue{Kind: "at-rule", Source: source, Name: "@" + diagnosticText(r.Name, 128)})
		case *MediaRule:
			w.rules(r.Rules, source, depth+1)
		case *LayerBlockRule:
			w.rules(r.Rules, source, depth+1)
		case *SupportsRule:
			w.rules(r.Rules, source, depth+1)
		case *ScopeRule:
			w.rules(r.Rules, source, depth+1)
		case *StartingStyleRule:
			w.rules(r.Rules, source, depth+1)
		case *ContainerRule:
			w.rules(r.Rules, source, depth+1)
		case *KeyframesRule:
			for _, frame := range r.Keyframes {
				if d.full() {
					d.Limited = true
					return
				}
				d.Rules++
				if frame != nil {
					d.declarations(source, frame.KeyText, frame.Decls)
				}
			}
			// Descriptors (font-face, counter-style, etc.) have their own
			// grammars; checking them as ordinary properties would falsely flag them.
		}
	}
}

// AddInline includes one authorized style attribute, subject to the same
// report limits. A zero-value report also works for inline-only audits.
func (d *InspectDiagnostics) AddInline(label, text string) {
	if d.Inline >= 64 || d.full() {
		d.Limited = true
		return
	}
	if !d.canParse(text) {
		return
	}
	d.Inline++
	// ParseDeclarations drops unsupported declarations; retain the raw
	// syntax so it can be checked against CSS.supports instead.
	d.declarations(diagnosticText(label, 512), "style", parseRawDeclarations(text))
}

func (d *InspectDiagnostics) full() bool {
	return d.Rules >= diagnosticRules || d.Declarations >= diagnosticDeclarations || len(d.Issues) >= diagnosticIssues
}

// Limit re-tokenization of compact declaration blocks independently of
// the number of declarations, since a single CSS value can be megabytes.
func (d *InspectDiagnostics) canParse(s string) bool {
	if len(s) > diagnosticBlockBytes || len(s) > diagnosticTotalBytes-d.parsedBytes {
		d.Limited = true
		return false
	}
	d.parsedBytes += len(s)
	return true
}

func (d *InspectDiagnostics) declarations(source, selector string, decls []Declaration) {
	for i := range decls {
		if d.Declarations >= diagnosticDeclarations || len(d.Issues) >= diagnosticIssues {
			d.Limited = true
			return
		}
		dec := &decls[i]
		d.Declarations++
		budget := min(diagnosticValueBytes, diagnosticTotalBytes-d.valueBytes)
		left := budget - len(dec.Name)
		if left < 0 || !diagnosticFits(dec.Value, &left, 0) {
			d.Limited = true
			continue
		}
		d.valueBytes += budget - left
		kind := ""
		def := lookupProp(dec.Name)
		switch {
		case def != nil && def.unimplemented:
			kind = "unimplemented"
		case !IsKnownProperty(dec.Name):
			kind = "property"
		case !SupportsDeclaration(dec.Name, dec.Value):
			kind = "value"
		case def != nil && def.ignored:
			// Cosmetic no-ops may be accepted by CSS.supports for compatibility.
			kind = "unimplemented"
		default:
			continue
		}
		d.Issues = append(d.Issues, InspectIssue{Kind: kind, Source: source, Selector: diagnosticText(selector, 256), Name: diagnosticText(dec.Name, 128), Value: diagnosticText(dec.ValueText(), 512)})
	}
}

// Charge for each token, including punctuation, and for all its strings
// before invoking property parsers or serialization.
func diagnosticFits(v []ComponentValue, left *int, depth int) bool {
	if depth > 32 {
		return false
	}
	for i := range v {
		t := &v[i]
		*left -= 8 + len(t.Value) + len(t.Repr) + len(t.Unit)
		if *left < 0 || len(t.Children) > 0 && !diagnosticFits(t.Children, left, depth+1) {
			return false
		}
	}
	return true
}

func diagnosticText(s string, limit int) string {
	if len(s) > limit {
		for limit > 0 && !utf8.RuneStart(s[limit]) {
			limit--
		}
		return strings.ToValidUTF8(s[:limit], "�") + "…"
	}
	return strings.Clone(strings.ToValidUTF8(s, "�"))
}
