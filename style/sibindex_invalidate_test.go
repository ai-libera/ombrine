package style

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"browser/css"
	"browser/dom"
	"browser/html"
)

func TestTreeCountingPseudoBox(t *testing.T) {
	doc := html.ParseString(`<!doctype html><style>
 section {container-type:inline-size}
 @container (width = calc(100px * sibling-index())) {
 span::before {content:"yes"}
 span::first-letter {color:red}
 }
 </style><main><i></i><section><span>X</span></section></main>`, html.ParseOptions{})
	r := newTracked(doc)
	n := doc.Body().FirstChild.LastChild.FirstChild
	r.Style(n)
	r.SetContainerSizes(map[*dom.Node][2]float64{n.Parent: {100, 100}})
	r.Style(n)
	for _, p := range []css.PseudoElement{css.PseudoBefore, css.PseudoFirstLetter} {
		if r.PseudoBox(n, p) != nil {
			t.Fatal("unexpected initial box")
		}
	}
	n.Parent.PrevSibling.Remove()
	for _, p := range []css.PseudoElement{css.PseudoBefore, css.PseudoFirstLetter} {
		if r.PseudoBox(n, p) == nil {
			t.Errorf("missing pseudo %v after removal", p)
		}
	}
}

func TestTreeCountingEquivalence(t *testing.T) {
	for i, sheet := range []string{
		`li:nth-child(odd){color:red} li:nth-last-child(2) b{order:4} li:only-child::before{content:"only"}`,
		`li:nth-child(2n+1 of .x){order:7} li:nth-last-child(even of .x)::after{content:"even"}`,
		`ul{--w:calc(1px * sibling-index())} li.x{width:var(--w)} li:not(.x){order:sibling-count()}`,
		`li::before{content:"";order:sibling-count()} li::first-line{font-size:calc(2px * sibling-index())}`,
		`li:nth-child(even){font-size:calc(3px * sibling-count())} li:only-child b{color:red} li:nth-last-child(odd)::after{content:"";order:sibling-index()}`,
		`li:\6e th-last-child(even){order:5}`,
	} {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			doc := html.ParseString(`<!doctype html><style>`+sheet+`</style><ul> <!--a--></ul><ul></ul>`, html.ParseOptions{})
			inc := newTracked(doc)
			lists := doc.Body().Children()
			check := func(step int) {
				ref := NewResolver(doc)
				doc.Walk(func(n *dom.Node) bool {
					if n.Type != dom.ElementNode {
						return true
					}
					for _, p := range []css.PseudoElement{css.PseudoNone, css.PseudoBefore, css.PseudoAfter, css.PseudoFirstLine} {
						get := func(r *Resolver) *css.ComputedStyle {
							if p == css.PseudoNone {
								return r.Style(n)
							}
							return r.PseudoBox(n, p)
						}
						a, b := get(inc), get(ref)
						if d := css.DiffStyles(a, b); d != 0 {
							t.Fatalf("step %d <%s> pseudo %v differs from full restyle (%v)", step, n.LocalName, p, d)
						}
					}
					return true
				})
			}
			item := func(x bool) *dom.Node {
				n := doc.CreateElement("li")
				if x {
					n.SetAttribute("class", "x")
				}
				n.AppendChild(doc.CreateElement("b"))
				return n
			}
			check(-1)
			// Exercise every insertion gap and its inverse up to length six.
			for size := 0; size <= 6; size++ {
				list := lists[0]
				for _, before := range append(list.ChildNodes(), nil) {
					for _, x := range []bool{false, true} {
						n := item(x)
						list.InsertBefore(n, before)
						check(size)
						n.Remove()
						check(size)
					}
				}
				list.AppendChild(item(size%2 == 0))
				check(size)
			}
			rng := rand.New(rand.NewSource(42))
			for step := 0; step < 100; step++ {
				for j := rng.Intn(4); j >= 0; j-- {
					src, dst := lists[rng.Intn(2)], lists[rng.Intn(2)]
					nodes := src.ChildNodes()
					gaps := append(dst.ChildNodes(), nil)
					before := gaps[rng.Intn(len(gaps))]
					if len(nodes) == 0 || len(nodes) < 10 && rng.Intn(3) == 0 {
						if rng.Intn(5) == 0 {
							dst.InsertBefore(doc.CreateTextNode(" "), before)
						} else {
							dst.InsertBefore(item(rng.Intn(2) == 0), before)
						}
					} else {
						n := nodes[rng.Intn(len(nodes))]
						if rng.Intn(2) == 0 {
							n.Remove()
						} else {
							dst.InsertBefore(n, before)
						}
					}
				}
				check(100 + step)
			}
		})
	}
}

func BenchmarkTreeCounting(b *testing.B) {
	for _, tc := range []struct{ name, sheet string }{
		{"index", "li{order:sibling-index()}"}, {"count", "li.x{order:sibling-count()}"}, {"nth", "li.x:nth-child(2n+1){order:1}"}, {"reverse", "li.x:nth-last-child(odd){order:1}"}, {"only", "li.x:only-child{order:1}"},
	} {
		for _, end := range []bool{false, true} {
			b.Run(fmt.Sprintf("%s/end=%t", tc.name, end), func(b *testing.B) {
				doc := html.ParseString(`<!doctype html><style>`+tc.sheet+`</style><ul><li class=x></li>`+strings.Repeat("<li></li>", 2047)+"</ul>", html.ParseOptions{})
				r := newTracked(doc)
				list := doc.Body().FirstChild
				styleAll(doc, r)
				before := list.FirstChild
				if end {
					before = nil
				}
				n := doc.CreateElement("li")
				b.ReportAllocs()
				for b.Loop() {
					list.InsertBefore(n, before)
					r.Settle()
					n.Remove()
					r.Settle()
				}
			})
		}
	}
}

func TestTreeCountingManyContainers(t *testing.T) {
	for _, count := range []int{20, 65} {
		var rules, body strings.Builder
		for i := 0; i < count; i++ {
			fmt.Fprintf(&rules, "@container c%d (width = calc(100px * sibling-index())) {span {--q%d: yes}}", i, i)
			fmt.Fprintf(&body, `<i></i><div id=c%d style="container:c%d / inline-size">`, i, i)
		}
		doc := html.ParseString("<!doctype html><style>"+rules.String()+"</style>"+body.String()+"<span id=target></span>", html.ParseOptions{})
		r := newTracked(doc)
		n := doc.GetElementByID("target")
		sizes := map[*dom.Node][2]float64{}
		for p := n.Parent; p != doc.Body(); p = p.Parent {
			sizes[p] = [2]float64{100, 100}
		}
		r.SetContainerSizes(sizes)
		if r.Style(n).GetPropertyValue("--q0") != "" {
			t.Fatal("unexpected initial match")
		}
		if r.siblings.overflow != (count > maxReaderInputs) {
			t.Fatalf("%d containers, overflow=%v, reads=%d", count, r.siblings.overflow, r.siblings.edges)
		}
		for p := n.Parent; p != doc.Body(); p = p.Parent {
			p.PrevSibling.Remove()
		}
		for i := 0; i < count; i++ {
			if r.Style(n).GetPropertyValue(fmt.Sprintf("--q%d", i)) != "yes" {
				t.Fatalf("missing match %d of %d", i, count)
			}
		}
	}
}

func TestTreeCountingEviction(t *testing.T) {
	doc := html.ParseString(`<!doctype html><style>
 section{container-type:inline-size}
 @container (width > 0px){span{order:sibling-count()}}
 span::after{content:"";order:sibling-index()}
 </style><section><span></span></section>`, html.ParseOptions{})
	r := newTracked(doc)
	parent := doc.Body().FirstChild
	n := parent.FirstChild
	r.SetContainerSizes(map[*dom.Node][2]float64{parent: {100, 100}})
	r.Style(n)
	r.PseudoStyle(n, css.PseudoAfter)
	if r.siblings.edges != 2 {
		t.Fatalf("got %d reads", r.siblings.edges)
	}
	r.SetContainerSizes(nil)
	n.Remove()
	if r.siblings.edges != 0 || len(r.siblings.readers)+len(r.siblings.inputs)+len(r.siblings.indexes) != 0 {
		t.Fatal("retained detached reader")
	}
}

func TestTreeCountingScope(t *testing.T) {
	doc := html.ParseString(`<!doctype html><style>
 .x:nth-child(2n+1){color:red}
 .i{order:sibling-index()}
 .c{order:sibling-count()}
 </style><ul><li class=i></li><li class=c></li><li></li><li class=i></li></ul><ol></ol>`, html.ParseOptions{})
	r := newTracked(doc)
	styleAll(doc, r)
	list := doc.Body().FirstChild
	items := list.Children()
	if r.feat.sibling {
		t.Fatal("An+B treated as a sibling combinator")
	}
	list.InsertBefore(doc.CreateElement("li"), items[2])
	if len(r.restyle) != 2 || r.cache[items[2]] == nil {
		t.Fatalf("wrong scope: %d scheduled", len(r.restyle))
	}
	for _, i := range []int{1, 3} {
		if _, ok := r.restyle[items[i]]; !ok {
			t.Fatalf("item %d skipped", i)
		}
	}
	r.Settle()
	items[1].RemoveAttribute("class")
	r.Settle()
	list.AppendChild(doc.CreateElement("li"))
	if len(r.restyle) != 0 {
		t.Fatal("append invalidated indexes or stale count")
	}
	r.Settle()
	r.siblings.steps = maxAnchorWalk
	list.InsertBefore(doc.CreateElement("li"), items[0])
	if r.clean {
		t.Fatal("walk overflow did not request full flush")
	}
	if got := r.Style(items[0]).GetPropertyValue("order"); got != "2" {
		t.Fatalf("after fallback order=%s", got)
	}
}

func TestTreeCountingContainer(t *testing.T) {
	doc := html.ParseString(`<!doctype html><style>
 @property --length { syntax: "<length>"; initial-value: 0px; inherits: false; }
 section {container-type:inline-size;--length:200px}
 @container (width = calc(100px * sibling-count())) { span {order:7} }
 @container style(--length: calc(200px * sibling-index())) { span {width:13px} }
 </style><main><i></i><section><span></span><b></b></section><i></i></main>`, html.ParseOptions{})
	r := newTracked(doc)
	c := doc.Body().FirstChild.FirstChild.NextSibling
	n := c.FirstChild
	r.SetContainerSizes(map[*dom.Node][2]float64{c: {200, 100}})
	styleAll(doc, r)
	check := func(order, width string) {
		cs := r.Style(n)
		if got := cs.GetPropertyValue("order"); got != order {
			t.Errorf("order=%s, want %s", got, order)
		}
		if got := cs.GetPropertyValue("width"); got != width {
			t.Errorf("width=%s, want %s", got, width)
		}
	}
	check("0", "auto")
	c.NextSibling.Remove()
	if len(r.restyle) != 1 || r.cache[c.LastChild] == nil {
		t.Error("count change should affect only span")
	}
	check("7", "auto")
	c.PrevSibling.Remove()
	check("0", "13px")
}

func TestTreeCountingSelectors(t *testing.T) {
	for _, s := range []string{"li:nth-child(2n+1)", "li:nth-child(2n+1 of .x)", "li[class~=x]"} {
		l, err := css.ParseSelector(s)
		if err != nil || css.SelectorsUseSiblingCombinator(l) {
			t.Errorf("unexpected sibling combinator in %s (%v)", s, err)
		}
	}
	for _, s := range []string{"li+li", "li~li", "li:nth-child(2n+1 of i+li)", "li:is(i~li)", "li:has(+li)"} {
		l, err := css.ParseSelector(s)
		if err != nil || !css.SelectorsUseSiblingCombinator(l) {
			t.Errorf("missed sibling combinator in %s (%v)", s, err)
		}
	}
}

func TestTreeCountingUnrelatedList(t *testing.T) {
	doc := html.ParseString(`<!doctype html><style>
 li:only-child{color:red}
 i{order:calc(sibling-count() + sibling-index())}
 </style><div><i></i></div><ul>`+strings.Repeat("<li></li>", 128)+"</ul>", html.ParseOptions{})
	r := newTracked(doc)
	styleAll(doc, r)
	list := doc.Body().LastChild
	list.InsertBefore(doc.CreateElement("li"), list.FirstChild)
	if !r.clean || len(r.restyle) > 1 || r.siblings.steps > 1 {
		t.Fatalf("unrelated prepend walked %d siblings and scheduled %d styles", r.siblings.steps, len(r.restyle))
	}
}
