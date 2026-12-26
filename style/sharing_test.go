package style

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"browser/css"
	"browser/dom"
	"browser/html"
)

// Inspect the matched entry list to distinguish a cascade hit from
// ordinary group deduplication after the cascade.
func sharedEntries(cs *css.ComputedStyle) (key, entries uintptr) {
	k := reflect.ValueOf(cs).Elem().FieldByName("mpc")
	if k.IsNil() {
		return 0, 0
	}
	return k.Pointer(), k.Elem().FieldByName("ents").Pointer()
}

func TestSiblingSharing(t *testing.T) {
	doc := html.ParseString("<!doctype html><style>.x{color:red}</style><div class=x></div><div class=x></div>", html.ParseOptions{})
	r := NewResolver(doc)
	nodes := doc.GetElementsByClassName("x")
	a, b := r.Style(nodes[0]), r.Style(nodes[1])
	ka, ea := sharedEntries(a)
	kb, eb := sharedEntries(b)
	if a == b || ka == kb || ea == 0 || ea != eb {
		t.Fatal("expected separate styles sharing one matched entry list")
	}
}

func BenchmarkSiblingSharing(b *testing.B) {
	bench := func(name, src string) {
		b.Run(name, func(b *testing.B) {
			doc := html.ParseString(src, html.ParseOptions{})
			var nodes []*dom.Node
			doc.WalkShadowIncluding(func(n *dom.Node) bool {
				if n.Type == dom.ElementNode {
					nodes = append(nodes, n)
				}
				return true
			})
			disabled := os.Getenv("STYLE_DISABLE_SHARING") != ""
			b.ReportAllocs()
			for b.Loop() {
				r := NewResolver(doc)
				r.Engine.ShareStyles = !disabled
				for _, n := range nodes {
					r.Style(n)
				}
			}
			b.ReportMetric(float64(len(nodes)), "elements/op")
		})
	}
	bench("rows", "<!doctype html><style>.row{color:navy;border:1px solid;padding:4px;background:white;font-size:110%}.row span{font-weight:bold}</style>"+strings.Repeat("<div class=row><span>item</span><span>price</span></div>", 4000))
	if dir := os.Getenv("STYLE_PAGES"); dir != "" {
		paths, err := filepath.Glob(filepath.Join(dir, "*.html"))
		if err != nil || len(paths) == 0 {
			b.Fatal("no pages", err)
		}
		for _, p := range paths {
			data, err := os.ReadFile(p)
			if err != nil {
				b.Fatal(err)
			}
			bench(filepath.Base(p), string(data))
		}
	}
}

// Compare cold styles including dependency metadata. Incremental restyles
// may conservatively retain earlier dependencies, so compare values there.
func checkSharing(t *testing.T, label string, r *Resolver, cold bool) int {
	t.Helper()
	ref := NewResolver(r.Doc)
	ref.Engine.ShareStyles = false
	count := 0
	r.Doc.WalkShadowIncluding(func(n *dom.Node) bool {
		if n.Type != dom.ElementNode {
			return true
		}
		count++
		for p := css.PseudoNone; p < css.PseudoUnsupported; p++ {
			var a, b *css.ComputedStyle
			if p == css.PseudoNone {
				a, b = r.Style(n), ref.Style(n)
			} else {
				a, b = r.PseudoStyle(n, p), ref.PseudoStyle(n, p)
			}
			if a == b {
				continue
			}
			// DiffStyles treats separately parsed calc trees as changed.
			// Compare them structurally across independent resolvers.
			if !css.SameStyle(a, b) && (cold || css.DiffStyles(a, b) != 0) {
				t.Fatalf("%s: element %d <%s class=%q> pseudo %d differs", label, count, n.LocalName, n.ClassName(), p)
			}
		}
		return true
	})
	return count
}

func TestSharingMutations(t *testing.T) {
	doc := html.ParseString(`<!doctype html><style>
 section { --theme: red }
 section.dark { --theme: blue }
 .x { color:var(--theme); padding:3px }
 .x:hover { color:lime }
 .x[data-n] { margin-left:attr(data-n px) }
 .x[data-n]::before { content:attr(data-n) }
 .x:has(b) { background:teal }
 .x + .y { font-weight:bold }
 .x:nth-child(odd) { border:1px solid }
 .position { padding-left:calc(sibling-index() * 1px) }
 </style><section><div class=x></div><div class=x></div><div class=x></div><div class=x></div><div class=position></div><div class=position></div></section>`, html.ParseOptions{})
	nodes := doc.GetElementsByClassName("x")
	a, b := nodes[0], nodes[2]
	r := newFullyTracked(doc)
	checkSharing(t, "cold", r, true)
	a.SetClassName("y")
	checkSharing(t, "class", r, false)
	b.SetState(dom.StateHover, true)
	checkSharing(t, "hover", r, false)
	b.SetState(dom.StateHover, false)
	a.SetClassName("x")
	a.SetAttribute("data-n", "4")
	b.SetAttribute("data-n", "9")
	checkSharing(t, "attributes", r, false)
	a.SetAttribute("data-n", "12")
	checkSharing(t, "attr value", r, false)
	if err := b.AppendChild(doc.CreateElement("b")); err != nil {
		t.Fatal(err)
	}
	checkSharing(t, "child", r, false)
	a.Parent.SetClassName("dark")
	checkSharing(t, "inheritance", r, false)
	if err := a.Parent.InsertBefore(b, a); err != nil {
		t.Fatal(err)
	}
	checkSharing(t, "reorder", r, false)
}

// STYLE_WPT points to a local checkout. Only static HTML and embedded
// styles are processed. No scripts run or external resources are fetched.
func TestSharingCorpus(t *testing.T) {
	if testing.Short() {
		t.Skip("corpus")
	}
	roots := []string{"../testdata", "../layout/testdata", "../textgrid/testdata", "../reader/testdata", "../webapi/testdata"}
	if dir := os.Getenv("STYLE_PAGES"); dir != "" {
		roots = append(roots, dir)
	}
	if wpt := os.Getenv("STYLE_WPT"); wpt != "" {
		for _, sub := range []string{"selectors", "css-cascade", "css-variables"} {
			roots = append(roots, filepath.Join(wpt, "css", sub))
		}
	}
	for _, root := range roots {
		pages, elements := 0, 0
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.Type().IsRegular() || (filepath.Ext(path) != ".html" && filepath.Ext(path) != ".htm") {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			r := NewResolver(html.ParseString(string(data), html.ParseOptions{}))
			elements += checkSharing(t, path, r, true)
			pages++
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if pages == 0 {
			t.Fatalf("no HTML in %s", root)
		}
		t.Logf("%s: %d pages, %d elements", root, pages, elements)
	}
}

func TestSharingCousins(t *testing.T) {
	doc := html.ParseString(`<!doctype html><style>
 section{opacity:.5}
 .other{opacity:.9}
 span{color:red;opacity:inherit}
 </style><section><span class=x></span></section><section><span class=x></span></section><section class=other><span class=x></span></section>`, html.ParseOptions{})
	r := newFullyTracked(doc)
	nodes := doc.GetElementsByClassName("x")
	a, b, c := r.Style(nodes[0]), r.Style(nodes[1]), r.Style(nodes[2])
	_, ea := sharedEntries(a)
	_, eb := sharedEntries(b)
	if a == b || ea == 0 || ea != eb || a.Opacity != b.Opacity || b.Opacity == c.Opacity {
		t.Fatal("cousins did not inherit their parents' opacity")
	}
	checkSharing(t, "cousins", r, true)
	nodes[0].Parent.SetClassName("other")
	checkSharing(t, "parent class", r, false)
}

func TestSharingExclusions(t *testing.T) {
	for _, pair := range []string{
		`<div id=a></div><div id=b></div>`,
		`<div style="color:blue"></div><div style="color:blue"></div>`,
		`<div class=a></div><div class=b></div>`,
		`<div></div><span></span>`,
		`<div class=n data-n=1></div><div class=n data-n=2></div>`,
		`<div class=pos></div><div class=pos></div>`,
	} {
		doc := html.ParseString(`<!doctype html><style>
 div, span { color:red }
 .n { margin-left:attr(data-n px) }
 .pos { margin-left:calc(sibling-index() * 1px) }
 </style><section>`+pair+`</section>`, html.ParseOptions{})
		r := NewResolver(doc)
		parent := doc.GetElementsByTagName("section")[0]
		_, a := sharedEntries(r.Style(parent.FirstChild))
		_, b := sharedEntries(r.Style(parent.LastChild))
		if a != 0 && a == b {
			t.Errorf("unexpected sharing for %s", pair)
		}
		checkSharing(t, pair, r, true)
	}
}
