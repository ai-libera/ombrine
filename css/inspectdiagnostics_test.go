package css

import (
	"strings"
	"testing"
)

func TestInspectDiagnostics(t *testing.T) {
	sheet := ParseStylesheet(`@import "child.css"; @import "private.css"; @strange x;
 .x {unknown-prop: foo; color: red; width: banana; zoom: 2; text-size-adjust: auto; --x:foo; display:grid}
 @font-face {font-family:x;src:url(x)}
 @media print {p{mystery:1}}`, "app.css", OriginAuthor)
	child := ParseStylesheet("b {unknown-child: true}", "child.css", OriginAuthor)
	child.Rules = append(child.Rules, &ImportRule{Sheet: sheet})
	child.Errors = 2
	hidden := ParseStylesheet("a{secret:123}", "private.css", OriginAuthor)
	sheet.Imports[0].Sheet = child
	sheet.Imports[1].Sheet = hidden
	disabled := ParseStylesheet("a{secret:123}", "disabled", OriginAuthor)
	disabled.Disabled = true
	eng := NewEngine(DefaultUAStylesheet())
	eng.SetSheets([]*Stylesheet{sheet, disabled})
	eng.SetScopeSheets("shadow", []*Stylesheet{hidden})
	eng.SetUserSheets([]*Stylesheet{hidden})
	eng.Interrupt = func() bool { t.Fatal("interrupted"); return true }
	if d := eng.InspectDiagnostics(nil); d.Sheets != 0 {
		t.Fatal(d)
	}
	calls := 0
	rule := child.Rules[0].(*StyleRule)
	pending := rule.lazy.pending.Load()
	d := eng.InspectDiagnostics(func(s *Stylesheet) bool { calls++; return s != hidden })
	if !eng.dirty || eng.index != nil || rule.lazy.pending.Load() != pending || rule.parsed != nil {
		t.Fatal("inspection built the cascade or compiled a rule")
	}
	if calls != 3 || d.Sheets != 2 || d.Errors != 2+sheet.Errors || d.Limited {
		t.Fatalf("calls=%d, report=%+v", calls, d)
	}
	d.AddInline("#div", "height:oops; color:green")
	want := map[string]string{
		"unknown-child": "property", "@strange": "at-rule",
		"unknown-prop": "property", "height": "value", "width": "value",
		"zoom": "unimplemented", "text-size-adjust": "unimplemented",
		"mystery": "property",
	}
	for _, issue := range d.Issues {
		if want[issue.Name] != issue.Kind {
			t.Errorf("unexpected issue %+v", issue)
		}
		delete(want, issue.Name)
		if issue.Name == "unknown-child" && issue.Source != "child.css" {
			t.Error(issue)
		}
	}
	if len(want) != 0 || len(d.Issues) != 8 || d.Issues[7].Source != "#div" || d.Issues[7].Value != "oops" {
		t.Fatalf("missing %v in %+v", want, d)
	}
}

func TestInspectDiagnosticsLimits(t *testing.T) {
	var d InspectDiagnostics
	d.AddInline("large", strings.Repeat("x", diagnosticBlockBytes+1))
	if !d.Limited || d.Inline != 0 {
		t.Fatal(d)
	}
	d = InspectDiagnostics{}
	d.AddInline("many", strings.Repeat("unknown:p;", diagnosticIssues+1))
	if !d.Limited || len(d.Issues) != diagnosticIssues {
		t.Fatal(d)
	}
	d = InspectDiagnostics{}
	for range 65 {
		d.AddInline("x", "color:red")
	}
	if !d.Limited || d.Inline != 64 {
		t.Fatal(d)
	}
	sheet := ParseStylesheet("div {color:"+strings.Repeat("x", diagnosticValueBytes)+"}", "large", OriginAuthor)
	eng := NewEngine(nil)
	eng.SetSheets([]*Stylesheet{sheet})
	d = eng.InspectDiagnostics(func(*Stylesheet) bool { return true })
	if !d.Limited || len(d.Issues) > 0 {
		t.Fatal(d)
	}
}
