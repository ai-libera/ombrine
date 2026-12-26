package reader

import (
	"strings"
	"testing"
)

func TestLinkBreaks(t *testing.T) {
	for _, tc := range []struct{ html, want string }{
		{"the full\nreference guide", "[the full reference guide](https://a.test/)"},
		{"one<br>two", "[one](https://a.test/)\n[two](https://a.test/)"},
		{"<strong>one\ntwo<br>three</strong>", "[**one two**](https://a.test/)\n[**three**](https://a.test/)"},
		{"<br>one<br> <br>two<br>", "[one](https://a.test/)\n[two](https://a.test/)"},
	} {
		a := Article{Content: parse(t, `<p><a href="https://a.test/">`+tc.html+`</a></p>`).Body()}
		if got := strings.TrimSpace(a.Markdown(0)); got != tc.want {
			t.Errorf("%q got %q want %q", tc.html, got, tc.want)
		}
	}
}

func TestLinkBreakBudget(t *testing.T) {
	a := Article{Content: parse(t, `<p><a href="https://a.test/`+strings.Repeat("x", 1000)+`">`+strings.Repeat("one<br>", 10000)+`</a></p>`).Body()}
	if got := a.Markdown(4096); len(got) > 4104 || strings.Count(got, "[one]") < 2 {
		t.Errorf("unexpected link output (%d bytes)", len(got))
	}
}

func TestLinkBreakExtract(t *testing.T) {
	src := `<article><p><a href="https://a.test/guide">the full
reference guide<br>next page</a></p><p>` + para + `</p><p>` + para + `</p></article>`
	a, err := Extract(parse(t, src), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got := a.Markdown(0); !strings.Contains(got, "[the full reference guide](https://a.test/guide)\n[next page](https://a.test/guide)") {
		t.Fatal(got)
	}
}

func TestLinkBreakPlainBudget(t *testing.T) {
	w := newTextWriter(true, 64)
	var b strings.Builder
	w.inline(&b, parse(t, `<a href="#section">one<br>two</a> <a>three<br>four</a>`).Body(), 0)
	if w.repeated != 0 || b.String() != "one\ntwo three\nfour" {
		t.Fatalf("plain labels %q charged %d destination bytes", b.String(), w.repeated)
	}
}
