package css

import (
	"strings"
	"testing"
)

func TestPageMarginBoxes(t *testing.T) {
	src := `
		@page :first {
			margin: 1in;
			@top-left { content: "Header"; color: red; }
			@bottom-center { content: counter(page); }
			@TOP-LEFT { font-size: 10pt; }
			@top-right foo { content: "invalid prelude"; }
			@bottom-right;
			@unknown-box { content: "ignored"; }
			size: A4;
		}
	`
	s := ParseStylesheet(src, "", OriginAuthor)
	if len(s.Rules) != 1 {
		t.Fatalf("got %d rules, want 1", len(s.Rules))
	}
	pr, ok := s.Rules[0].(*PageRule)
	if !ok {
		t.Fatalf("got %T, want *PageRule", s.Rules[0])
	}
	if pr.Selector != ":first" {
		t.Errorf("Selector = %q, want %q", pr.Selector, ":first")
	}
	if len(pr.Decls) != 2 {
		t.Errorf("len(Decls) = %d, want 2 (margin, size)", len(pr.Decls))
	}
	if len(pr.Margins) != 2 {
		t.Fatalf("len(Margins) = %d, want 2 (%v)", len(pr.Margins), pr.Margins)
	}
	tl := pr.Margins["top-left"]
	if len(tl) != 3 || tl[0].Name != "content" || tl[1].Name != "color" || tl[2].Name != "font-size" {
		t.Errorf("Margins[top-left] = %+v, want [content, color, font-size]", tl)
	}
	bc := pr.Margins["bottom-center"]
	if len(bc) != 1 || bc[0].Name != "content" {
		t.Errorf("Margins[bottom-center] = %+v, want [content]", bc)
	}
	txt := pr.CSSText()
	if !strings.Contains(txt, "@top-left") {
		t.Errorf("CSSText() = %q, want @top-left margin box preserved", txt)
	}
	if !strings.Contains(txt, "@bottom-center") {
		t.Errorf("CSSText() = %q, want @bottom-center margin box preserved", txt)
	}
	if strings.Contains(txt, "@top-right") || strings.Contains(txt, "@bottom-right") || strings.Contains(txt, "@unknown-box") {
		t.Errorf("CSSText() = %q, should not contain invalid/unknown margin boxes", txt)
	}
}

func TestPageMarginBoxesAll16AndRestrictions(t *testing.T) {
	var sb strings.Builder
	sb.WriteString("@page {\n")
	for _, name := range pageMarginBoxes {
		sb.WriteString("  @" + name + " { content: \"" + name + "\"; width: calc(sibling-index() * 1px); }\n")
	}
	sb.WriteString("  @media print { body { color: red; } }\n")
	sb.WriteString("}\n")

	s := ParseStylesheet(sb.String(), "", OriginAuthor)
	if len(s.Rules) != 1 {
		t.Fatalf("got %d rules, want 1", len(s.Rules))
	}
	pr := s.Rules[0].(*PageRule)
	if len(pr.Margins) != 16 {
		t.Fatalf("len(Margins) = %d, want 16", len(pr.Margins))
	}
	for _, name := range pageMarginBoxes {
		ds, ok := pr.Margins[name]
		if !ok {
			t.Errorf("missing margin box %q", name)
			continue
		}
		// sibling-index() declaration must be dropped by withoutTreeCounting.
		if len(ds) != 1 || ds[0].Name != "content" {
			t.Errorf("margin box %q decls = %+v, want only content (sibling-index stripped)", name, ds)
		}
	}
	if _, hasMedia := pr.Margins["media"]; hasMedia {
		t.Errorf("@media inside @page must not be stored as a margin box")
	}

	// Plain @page with no margin boxes keeps the exact legacy CSSText format.
	plain := ParseStylesheet("@page :first { margin: 1in; }", "", OriginAuthor)
	if got, want := plain.Rules[0].CSSText(), "@page :first { margin: 1in; }"; got != want {
		t.Errorf("plain @page CSSText = %q, want %q", got, want)
	}

	// Hostile repeated margin boxes are bounded.
	big := "@page { " + strings.Repeat("@top-left { color: red; } ", maxPageMarginDecls+50) + "}"
	bs := ParseStylesheet(big, "", OriginAuthor)
	bpr := bs.Rules[0].(*PageRule)
	if len(bpr.Margins["top-left"]) > maxPageMarginDecls {
		t.Errorf("repeated margin box decls = %d, exceeds bound %d", len(bpr.Margins["top-left"]), maxPageMarginDecls)
	}
}
