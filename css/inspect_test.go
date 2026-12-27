package css

import (
	"strings"
	"testing"
)

func TestInspectRulesMatchIndex(t *testing.T) {
	eng := NewEngine(DefaultUAStylesheet())
	eng.SetUserSheets([]*Stylesheet{ParseStylesheet("p {color: gray}", "", OriginUser)})
	eng.SetSheets([]*Stylesheet{ParseStylesheet("p, #p { margin: 20px; } :where(#p) {color: var(--color)}", "", OriginAuthor)})
	n := simpleTree().find("p")
	for i := 0; i < 2; i++ {
		if cs := computeChain(eng, n); cs.GetPropertyValue("margin-left") != "20px" {
			t.Fatal("missing margin")
		}
		rules, more := eng.InspectRules(n, 2)
		if more || len(rules) != 2 || rules[0].Selector != "#p" || rules[0].Specificity != MakeSpecificity(1, 0, 0) || rules[0].Declarations[0].Name != "margin" || rules[1].Specificity != 0 {
			t.Fatalf("matched rules after index build %d: %+v", i, rules)
		}
		if rules, more := eng.InspectRules(n, 1); !more || len(rules) != 1 {
			t.Fatal("expected limit")
		}
		eng.Invalidate()
	}
}

func TestDeclarationSegments(t *testing.T) {
	raw := `--a:"x;y"; --b:url(data:;base64,aaa); --c:func(;);/*a;b*/ width:10px;;`
	parts := DeclarationSegments(raw)
	if len(parts) != 6 || strings.Join(parts, ";") != raw || parts[3] != "/*a;b*/ width:10px" {
		t.Fatalf("segments: %q", parts)
	}
}

func TestInspectRuleBodies(t *testing.T) {
	const before = "/* { */ .café {color:red} .also, #add /* comment */{"
	const body = " /* } */ --txt: 'a;}'; color: var(--color, blue) !important; "
	const after = "} /* } */ #add{ width: 10px }"
	const src = before + body + after
	s := ParseStylesheet(src, "", OriginAuthor)
	got := s.InspectRuleBodies(src)
	if len(got) != 3 || got[1] != (InspectRuleBody{before, body, after}) {
		t.Fatalf("bodies: %+v", got)
	}
	for _, block := range got {
		if block.Before+block.Text+block.After != src {
			t.Fatal("source changed")
		}
	}
	s.Rules[2], _ = ParseRule("#add{width: 99px}", s)
	if s.InspectRuleBodies(src) != nil {
		t.Fatal("missed a CSSOM edit to another rule")
	}
	for _, text := range []string{
		"#add {color: red", "#add{color: red; /* }", "#add{&:hover{color:red}}",
		"@import 'other'; #add{color:red}",
		"#add{width:8px}\r\n", strings.Repeat("x{}", 129), strings.Repeat(" ", 16<<10) + "p{}",
	} {
		if gs := ParseStylesheet(text, "", OriginAuthor).InspectRuleBodies(text); gs != nil {
			t.Errorf("editable unsupported sheet %.60q: %d blocks", text, len(gs))
		}
	}
}

func TestInspectRuleBodiesMedia(t *testing.T) {
	const src = "@media all {p{width:3px}} #add{color: white} @media (max-width:640px){button{padding:10px}}"
	s := ParseStylesheet(src, "", OriginAuthor)
	got := s.InspectRuleBodies(src)
	if len(got) != 3 || got[0] != (InspectRuleBody{}) || got[1].Text != "color: white" || got[2] != (InspectRuleBody{}) {
		t.Fatalf("bodies: %+v", got)
	}
	s.Rules[2].(*MediaRule).Media = ParseMediaQueryList("print")
	if s.InspectRuleBodies(src) != nil {
		t.Fatal("missed a media list edit")
	}
	s = ParseStylesheet(src, "", OriginAuthor)
	s.Rules[0].(*MediaRule).Rules[0], _ = ParseRule("p{width:4px}", s)
	if s.InspectRuleBodies(src) != nil {
		t.Fatal("missed a CSSOM edit inside @media")
	}
}
