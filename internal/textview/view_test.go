package textview

import (
	"strings"
	"testing"
)

func TestGolden(t *testing.T) {
	for _, tc := range []struct{ lang, src, want string }{
		{"go", "func f() { // <", "<span class=\"kw\">func</span> f() { <span class=\"comment\">// &lt;</span>"},
		{"patch", "+new", `<span class="add">+new</span>`},
		{"diff", "-old", `<span class="del">-old</span>`},
		{"diff", "@@ hunk", `<span class="kw">@@ hunk</span>`},
		{"py", "x = 'hello'", `x = <span class="str">&#39;hello&#39;</span>`},
	} {
		var r renderer
		r.line(tc.src, language(tc.lang))
		if r.String() != tc.want {
			t.Errorf("%s got %q", tc.lang, r.String())
		}
	}
	v := New("# Intro\n\n| A | B |\n|---|---|\n| ~~no~~ | **yes** |\n\n- [x] task\n\n```go\nfunc\n```", "", true, false, false)
	var r renderer
	toc := r.markdown(v)
	if toc != `<li><a href="#md-1">Intro</a></li>` || r.String() != `<h1 id="md-1">Intro</h1><table><tr><th>A</th><th>B</th></tr><tr><td><s>no</s></td><td><strong>yes</strong></td></tr></table><ul class="depth0"><li>☑ task</li></ul><pre><code><span class="kw">func</span></code></pre>` {
		t.Errorf("got %s %s", toc, r.String())
	}
}

func TestTargets(t *testing.T) {
	for _, s := range []string{"../a", "/a", "//host/a", "a/b", "file:///a", "%2e%2e%2fa", "..%5ca", "data:x", "javascript:evil", "C:/a", "http://u:p@host"} {
		if target(s, true, true) {
			t.Errorf("allowed %q", s)
		}
	}
	v := New("![alt](./a.png) [relative](a.md) https://example.org\n\n<img src=x>\n\n[a](javascript:x)\n\n\u202e\x1b", "", true, true, false)
	out := v.Body()
	for _, s := range []string{"[alt]", `href="a.md"`, `href="https://example.org"`, "&lt;img", "[U+202E][U+001B]"} {
		if !strings.Contains(out, s) {
			t.Error(s, out)
		}
	}
	if strings.Contains(out, "<img") || strings.Contains(out, `href="javascript:`) {
		t.Fatal(out)
	}
	v.Images = true
	if !strings.Contains(v.Body(), `<img alt="alt" src="./a.png">`) {
		t.Fatal(v.Body())
	}
}

func TestBudgets(t *testing.T) {
	for _, s := range []string{strings.Repeat("[", 50<<20), strings.Repeat("x", 1<<20), strings.Repeat("# a\n", 10000), strings.Repeat("> ", 1<<17)} {
		for _, md := range []bool{false, true} {
			v := New(s, "go", md, false, false)
			if !v.Partial || len(v.Text) > MaxBytes+8 || len(v.Body()) > 2<<20 {
				t.Fatal("unbounded preview")
			}
		}
	}
	var r renderer
	r.line(strings.Repeat("func ", 1000), "code")
	if r.runs != 0 {
		t.Fatal("long line highlighted")
	}
}

func FuzzPreview(f *testing.F) {
	f.Add("![badge](javascript:x)\n\n```go\nfunc\\\n```")
	f.Add("# T\n\nA|B\n-|:-\n[|]")
	f.Fuzz(func(t *testing.T, s string) {
		v := New(s, "go", true, true, false)
		out := v.Body()
		if strings.Contains(out, "<script") || strings.Contains(out, "<img") || len(out) > 4<<20 {
			t.Fatal("unsafe preview")
		}
		for _, lang := range []string{"code", "hash", "markup", "diff", "sql"} {
			var r renderer
			r.line(v.Text, lang)
			if r.runs > maxRuns || strings.Contains(r.String(), "<script") {
				t.Fatal(lang)
			}
		}
	})
}
