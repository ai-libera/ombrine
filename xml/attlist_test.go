package xml

import (
	"errors"
	"strconv"
	"strings"
	"testing"
)

func TestAttlistDefaultsAndNamespaces(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{
			name: "fixed xmlns default",
			in: `<!DOCTYPE svg [
				<!ATTLIST svg xmlns CDATA #FIXED "http://www.w3.org/2000/svg">
			]><svg><rect/></svg>`,
			want: "#doctype svg \"\" \"\"\n" +
				"<{http://www.w3.org/2000/svg}svg {http://www.w3.org/2000/xmlns/}xmlns=\"http://www.w3.org/2000/svg\">\n" +
				"  <{http://www.w3.org/2000/svg}rect>\n",
		},
		{
			name: "fixed prefixed xmlns and attr default",
			in: `<!DOCTYPE r [
				<!ATTLIST r
					xmlns:x CDATA #FIXED "urn:x"
					x:a CDATA "def"
					b (yes|no) "yes"
					c NMTOKEN #IMPLIED
					d ID #REQUIRED
					e NOTATION (gif | png) "gif">
			]><r d="id1"><x:child/></r>`,
			want: "#doctype r \"\" \"\"\n" +
				"<{}r {}d=\"id1\" {http://www.w3.org/2000/xmlns/}xmlns:x=\"urn:x\" {urn:x}x:a=\"def\" {}b=\"yes\" {}e=\"gif\">\n" +
				"  <{urn:x}x:child>\n",
		},
		{
			name: "explicit attr overrides default and first declaration wins",
			in: `<!DOCTYPE r [
				<!ATTLIST r a CDATA "first" b CDATA "b1" d CDATA #IMPLIED>
				<!ATTLIST r a CDATA "second" c CDATA "c1" d CDATA "ignored">
			]><r b="explicit"/>`,
			want: "#doctype r \"\" \"\"\n" +
				"<{}r {}b=\"explicit\" {}a=\"first\" {}c=\"c1\">\n",
		},
		{
			name: "entity and char ref expansion and percent literal in default",
			in: `<!DOCTYPE r [
				<!ENTITY v "hello&#10;world">
				<!ATTLIST r a CDATA "&v;" w CDATA "100%">
			]><r/>`,
			want: "#doctype r \"\" \"\"\n" +
				"<{}r {}a=\"hello world\" {}w=\"100%\">\n",
		},
		{
			name: "declarations after pe ref ignored",
			in: `<!DOCTYPE r SYSTEM "r.dtd" [
				<!ENTITY % pe "x">
				<!ATTLIST r a CDATA "before">
				%pe;
				<!ATTLIST r b CDATA "after">
			]><r/>`,
			want: "#doctype r \"\" \"r.dtd\"\n" +
				"<{}r {}a=\"before\">\n",
		},
		{
			name: "empty attlist",
			in:   `<!DOCTYPE r [<!ATTLIST r>]><r/>`,
			want: "#doctype r \"\" \"\"\n<{}r>\n",
		},
		{
			name: "non-CDATA attribute normalization per XML 1.0 3.3.3",
			in: `<!DOCTYPE r [
				<!ATTLIST r
					a CDATA "  keep   spaces  "
					b NMTOKENS "  one   two  "
					c NMTOKENS #IMPLIED
					d ID #IMPLIED
					e (x|y) "  x  ">
			]><r c="  foo&#x9;  bar   baz  " d="  myid  "/>`,
			want: "#doctype r \"\" \"\"\n" +
				"<{}r {}c=\"foo\\t bar baz\" {}d=\"myid\" {}a=\"  keep   spaces  \" {}b=\"one two\" {}e=\"x\">\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := ParseString(tc.in, Options{})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := dump(doc); got != tc.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, tc.want)
			}
		})
	}
}

func TestAttlistMalformedAndBounds(t *testing.T) {
	bad := []struct {
		name, in, msg string
	}{
		{"lt in default", `<!DOCTYPE r [<!ATTLIST r a CDATA "1<2">]><r/>`, "'<' not allowed"},
		{"external entity in default", `<!DOCTYPE r [<!ENTITY ext SYSTEM "x"><!ATTLIST r a CDATA "&ext;">]><r/>`, "external entity"},
		{"pe in attlist markup", `<!DOCTYPE r [<!ATTLIST r %pe;>]><r/>`, "parameter entity"},
		{"missing space before next attdef", `<!DOCTYPE r [<!ATTLIST r a CDATA "1"b CDATA "2">]><r/>`, "whitespace"},
		{"invalid default keyword", `<!DOCTYPE r [<!ATTLIST r a CDATA #BOGUS>]><r/>`, "invalid default"},
		{"invalid attr type", `<!DOCTYPE r [<!ATTLIST r a BOGUS "1">]><r/>`, "invalid attribute type"},
		{"empty enumeration", `<!DOCTYPE r [<!ATTLIST r a () "1">]><r/>`, "enumeration"},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseString(tc.in, Options{})
			var se *SyntaxError
			if !errors.As(err, &se) || !strings.Contains(se.Msg, tc.msg) {
				t.Errorf("got %v, want *SyntaxError containing %q", err, tc.msg)
			}
		})
	}

	// Applying defaults must respect MaxAttrs.
	var sb strings.Builder
	sb.WriteString("<!DOCTYPE r [<!ATTLIST r")
	for i := 0; i < 15; i++ {
		sb.WriteString(" a" + strings.Repeat("x", i) + ` CDATA "1"`)
	}
	sb.WriteString(">]><r/>")
	expectLimitErr(t, "attlist max attrs", sb.String(), Options{Limits: Limits{MaxAttrs: 10}}, "more than 10 attributes")
}

func TestAttlistExpansionBounds(t *testing.T) {
	for _, tc := range []struct {
		name, value string
		count       int
	}{
		{"count", "", 10001},
		{"bytes", strings.Repeat("x", 1024), 1024},
	} {
		in := `<!DOCTYPE r [<!ATTLIST g a CDATA "` + tc.value + `">]><r>` + strings.Repeat("<g/>", tc.count) + "</r>"
		expectLimitErr(t, tc.name, in, Options{}, "ATTLIST default expansion")
	}
}

func TestAttlistImplied(t *testing.T) {
	var b strings.Builder
	b.WriteString("<!DOCTYPE r [<!ATTLIST g")
	for i := 0; i < 10000; i++ {
		b.WriteString(" a" + strconv.Itoa(i) + " CDATA #IMPLIED")
	}
	b.WriteString(` a0 NMTOKEN "ignored">]><r>`)
	b.WriteString(strings.Repeat("<g/>", 10001))
	b.WriteString("</r>")
	doc, err := ParseString(b.String(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.DocumentElement().FirstChild.Attrs) != 0 {
		t.Fatal("later default overrode #IMPLIED")
	}
}
