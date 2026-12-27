package engine

import (
	"strings"
	"testing"
)

func TestInspectMapPretty(t *testing.T) {
	const raw = `function pick(n){const t='😀;{}';const y=n/2;return y;}pick(2);`
	const want = `function pick(n){
  const t='😀;{}';
  const y=n/2;
  return y;
}
pick(2);`
	v := inspectPrettySource(raw)
	if v == nil || v.text != want || len(v.rows) != 6 {
		t.Fatalf("formatted script = %+v", v)
	}
	for i, row := range v.rows {
		if row.line != 1 || !v.shared(i+1) {
			t.Errorf("wrong generated location for row %d: %+v", i+1, row)
		}
	}
	col := byteToUTF16(raw, strings.Index(raw, "const y")) + 1
	if line, column := v.generated(3, 0); line != 1 || column != col {
		t.Errorf("wrong original position %d:%d, want 1:%d", line, column, col)
	}
	if line, column := v.display(1, col+6); line != 3 || column != 9 {
		t.Errorf("wrong formatted position %d:%d", line, column)
	}
}

func TestInspectMapPrettyPreservesText(t *testing.T) {
	literals := []string{
		`"escaped \" ; }"`,
		`'unmodified \u00fc ; {'`,
		`/[};/]+\/{2}/g`,
		"`line 1\nline 2 ${nested({x: `${y};`})}`",
		`/* multiple
lines; } */ true`,
	}
	script := "#!/usr/bin/env ombrine\r\nfunction x(){// skip these tokens ; }\u2028"
	for _, lit := range literals {
		script += "x=" + lit + ";"
	}
	script += "for(let i=0;i<10;i++){x+=i;}x=x.return/2;return /;{1}/.test(x);}\n//# sourceMappingURL=./here.map"
	v := inspectPrettySource(script)
	if v == nil {
		t.Fatal("failed to format a script with literals and comments")
	}
	for _, lit := range append(literals, "#!/usr/bin/env ombrine\r\n", "for(let i=0;i<10;i++)", "// skip these tokens ; }\u2028", "x.return/2", "return /;{1}/.test(x)", "//# sourceMappingURL=./here.map") {
		if !strings.Contains(v.text, lit) {
			t.Errorf("changed %q in %q", lit, v.text)
		}
	}
	for line, text := range inspectSourceLines(v.text) {
		if got := v.rowText(line); got != text {
			t.Errorf("formatted line %d = %q, want %q", line, got, text)
		}
	}
	for line, text := range inspectSourceLines(script) {
		for i := range text {
			column := byteToUTF16(text, i) + 1
			r, c := v.display(line, column)
			if l, col := v.generated(r, c); l != line || col != column {
				t.Fatalf("position %d:%d displayed at %d:%d maps back to %d:%d", line, column, r, c, l, col)
			}
		}
	}
}

func TestInspectMapPrettyLimits(t *testing.T) {
	for _, raw := range []string{
		"", "if(x){x++;", "function f(){a;/*", "x();a='bad;", "a();if(x)/a/.test(y);",
		"outer: while(true){break outer\n/[;]/.test('x')}",
		"function f(){return g()/2;}", "x();a=`incomplete ${x;", "a();x=[);", "x();\xff",
		"x();<!-- comments", "x();" + strings.Repeat(" ", inspectPrettyBytes),
		"x();v=" + strings.Repeat("2_", 3000) + "0n;",
		strings.Repeat("(", inspectPrettyDepth+1) + "b" + strings.Repeat(")", inspectPrettyDepth+1),
		strings.Repeat("a+", inspectPrettyTokens/2) + "b;", strings.Repeat(";", inspectPrettyLines+1),
	} {
		if v := inspectPrettySource(raw); v != nil {
			t.Errorf("formatted unsupported input %.80q", raw)
		}
	}
}
