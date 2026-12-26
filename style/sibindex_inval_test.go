package style

import (
	"testing"

	"browser/css"
	"browser/dom"
	"browser/html"
)

func TestSiblingIndexInvalidation(t *testing.T) {
	t.Run("direct_sibling_index", func(t *testing.T) {
		doc := html.ParseString(`<!DOCTYPE html><style>
			.item { margin-left: calc(sibling-index() * 10px); }
		</style><body><div id=list><p class=item id=a>a</p><p class=item id=b>b</p><p class=item id=c>c</p></div></body>`, html.ParseOptions{})
		r := newFullyTracked(doc)
		styleAll(doc, r)

		list := doc.GetElementByID("list")
		a := doc.GetElementByID("a")
		b := doc.GetElementByID("b")
		c := doc.GetElementByID("c")

		if got := r.Style(b).MarginLeft.Value; got != 20 {
			t.Fatalf("initial b margin-left = %v, want 20", got)
		}

		// Remove first sibling: b becomes 1, c becomes 2.
		list.RemoveChild(a)
		if got := r.Style(b).MarginLeft.Value; got != 10 {
			t.Errorf("after removing a: b margin-left = %v, want 10", got)
		}
		if got := r.Style(c).MarginLeft.Value; got != 20 {
			t.Errorf("after removing a: c margin-left = %v, want 20", got)
		}

		// Insert a new element before b: b becomes 2, c becomes 3.
		ins := doc.CreateElement("p")
		ins.SetAttribute("class", "item")
		list.InsertBefore(ins, b)
		if got := r.Style(ins).MarginLeft.Value; got != 10 {
			t.Errorf("after inserting before b: ins margin-left = %v, want 10", got)
		}
		if got := r.Style(b).MarginLeft.Value; got != 20 {
			t.Errorf("after inserting before b: b margin-left = %v, want 20", got)
		}
		if got := r.Style(c).MarginLeft.Value; got != 30 {
			t.Errorf("after inserting before b: c margin-left = %v, want 30", got)
		}
	})

	t.Run("sibling_count_updates_preceding_siblings", func(t *testing.T) {
		doc := html.ParseString(`<!DOCTYPE html><style>
			.item { padding-left: calc(sibling-count() * 5px); }
		</style><body><div id=list><p class=item id=a>a</p><p class=item id=b>b</p></div></body>`, html.ParseOptions{})
		r := newFullyTracked(doc)
		styleAll(doc, r)

		list := doc.GetElementByID("list")
		a := doc.GetElementByID("a")
		b := doc.GetElementByID("b")

		if got := r.Style(a).PaddingLeft.Value; got != 10 {
			t.Fatalf("initial a padding-left = %v, want 10", got)
		}

		// Append at the end: preceding siblings a and b must update from 2 -> 3.
		c := doc.CreateElement("p")
		c.SetAttribute("class", "item")
		list.AppendChild(c)
		if got := r.Style(a).PaddingLeft.Value; got != 15 {
			t.Errorf("after append: a padding-left = %v, want 15", got)
		}
		if got := r.Style(b).PaddingLeft.Value; got != 15 {
			t.Errorf("after append: b padding-left = %v, want 15", got)
		}

		// Remove last child: preceding siblings update from 3 -> 2.
		list.RemoveChild(c)
		if got := r.Style(a).PaddingLeft.Value; got != 10 {
			t.Errorf("after remove last: a padding-left = %v, want 10", got)
		}
	})

	t.Run("via_custom_property_and_pseudo", func(t *testing.T) {
		doc := html.ParseString(`<!DOCTYPE html><style>
			#box { --idx: calc(sibling-index() * 1px); }
			.row { margin-left: var(--idx); }
			.row::before { content: ""; margin-top: calc(sibling-index() * 2px); }
		</style><body><div id=box><div class=row id=r1></div><div class=row id=r2></div></div></body>`, html.ParseOptions{})
		r := newFullyTracked(doc)
		styleAll(doc, r)
		r1 := doc.GetElementByID("r1")
		r2 := doc.GetElementByID("r2")
		box := doc.GetElementByID("box")

		if ps := r.PseudoStyle(r2, css.PseudoBefore); ps == nil || ps.MarginTop.Value != 4 {
			t.Fatalf("initial r2::before margin-top = %v, want 4", ps)
		}
		if got := r.Style(r2).MarginLeft.Value; got != 2 {
			t.Fatalf("initial r2 margin-left = %v, want 2", got)
		}

		box.RemoveChild(r1)
		if got := r.Style(r2).MarginLeft.Value; got != 1 {
			t.Errorf("after removing r1: r2 margin-left = %v, want 1", got)
		}
		if ps := r.PseudoStyle(r2, css.PseudoBefore); ps == nil || ps.MarginTop.Value != 2 {
			t.Errorf("after removing r1: r2::before margin-top = %v, want 2", ps.MarginTop.Value)
		}
	})

	t.Run("inline_style_sibling_index_and_count", func(t *testing.T) {
		doc := html.ParseString(`<!DOCTYPE html><body><div id=list><p id=a style="padding-left: calc(sibling-count() * 4px)"></p><p id=b style="margin-left: calc(sibling-index() * 7px)"></p></div></body>`, html.ParseOptions{})
		r := newFullyTracked(doc)
		styleAll(doc, r)

		list := doc.GetElementByID("list")
		a := doc.GetElementByID("a")
		b := doc.GetElementByID("b")

		if got := r.Style(a).PaddingLeft.Value; got != 8 {
			t.Fatalf("initial a padding-left = %v, want 8", got)
		}
		if got := r.Style(b).MarginLeft.Value; got != 14 {
			t.Fatalf("initial b margin-left = %v, want 14", got)
		}

		// Append c: a's sibling-count() becomes 3 -> 12px.
		c := doc.CreateElement("p")
		list.AppendChild(c)
		if got := r.Style(a).PaddingLeft.Value; got != 12 {
			t.Errorf("after append: a padding-left = %v, want 12", got)
		}

		// Remove a: b's sibling-index() becomes 1 -> 7px.
		list.RemoveChild(a)
		if got := r.Style(b).MarginLeft.Value; got != 7 {
			t.Errorf("after remove a: b margin-left = %v, want 7", got)
		}
	})

	t.Run("cssom_inserted_rule_uses_sibling_index", func(t *testing.T) {
		doc := html.ParseString(`<!DOCTYPE html><style>.x { color: red; }</style><body><div id=list><p class=k id=a></p><p class=k id=b></p></div></body>`, html.ParseOptions{})
		r := newFullyTracked(doc)
		styleAll(doc, r)

		sheet := r.Sheets()[0]
		nr, ok := css.ParseRule(`.k { margin-left: calc(sibling-index() * 3px); }`, sheet)
		if !ok {
			t.Fatal("ParseRule failed")
		}
		sheet.Rules = append(sheet.Rules, nr)
		if !r.NoteRulesChanged(sheet, []css.Rule{nr}) {
			doc.BumpVersion()
			r.Invalidate()
		}
		list := doc.GetElementByID("list")
		a := doc.GetElementByID("a")
		b := doc.GetElementByID("b")
		if got := r.Style(b).MarginLeft.Value; got != 6 {
			t.Fatalf("after insertRule: b margin-left = %v, want 6", got)
		}
		list.RemoveChild(a)
		if got := r.Style(b).MarginLeft.Value; got != 3 {
			t.Errorf("after remove a: b margin-left = %v, want 3", got)
		}
	})

	t.Run("matches_fresh_resolver_on_mutations", func(t *testing.T) {
		doc := html.ParseString(`<!DOCTYPE html><style>
			li { margin-left: calc(sibling-index() * 2px); padding-left: calc(sibling-count() * 3px); }
		</style><body><ul id=u><li id=i1>1</li><li id=i2>2</li><li id=i3>3</li></ul></body>`, html.ParseOptions{})
		r := newFullyTracked(doc)
		styleAll(doc, r)

		u := doc.GetElementByID("u")
		i1 := doc.GetElementByID("i1")
		i3 := doc.GetElementByID("i3")

		// Move i3 before i1
		u.InsertBefore(i3, i1)
		compareFresh(t, "after move", doc, r)

		// Remove i1
		u.RemoveChild(i1)
		compareFresh(t, "after remove", doc, r)

		// Append new item
		n := doc.CreateElement("li")
		u.AppendChild(n)
		compareFresh(t, "after append", doc, r)
	})

	t.Run("escaped_lazy_rule_and_inline_style", func(t *testing.T) {
		doc := html.ParseString(`<!DOCTYPE html><style>
			.item { margin-left: calc(\73 ibling-index() * 10px); }
		</style><body>
			<div id=list><p class=item id=a>a</p><p class=item id=b>b</p></div>
			<div id=ilist><p id=ia style="padding-left: calc(sibling\2d count() * 4px)"></p><p id=ib style="margin-left: calc(\73 ibling-index() * 7px)"></p></div>
		</body>`, html.ParseOptions{})
		r := newFullyTracked(doc)
		styleAll(doc, r)

		list := doc.GetElementByID("list")
		a := doc.GetElementByID("a")
		b := doc.GetElementByID("b")
		if got := r.Style(b).MarginLeft.Value; got != 20 {
			t.Fatalf("initial escaped lazy rule b margin-left = %v, want 20", got)
		}
		list.RemoveChild(a)
		if got := r.Style(b).MarginLeft.Value; got != 10 {
			t.Errorf("after removing a: escaped lazy rule b margin-left = %v, want 10", got)
		}

		ilist := doc.GetElementByID("ilist")
		ia := doc.GetElementByID("ia")
		ib := doc.GetElementByID("ib")
		if got := r.Style(ia).PaddingLeft.Value; got != 8 {
			t.Fatalf("initial escaped inline ia padding-left = %v, want 8", got)
		}
		if got := r.Style(ib).MarginLeft.Value; got != 14 {
			t.Fatalf("initial escaped inline ib margin-left = %v, want 14", got)
		}
		ic := doc.CreateElement("p")
		ilist.AppendChild(ic)
		if got := r.Style(ia).PaddingLeft.Value; got != 12 {
			t.Errorf("after append: escaped inline ia padding-left = %v, want 12", got)
		}
		ilist.RemoveChild(ia)
		if got := r.Style(ib).MarginLeft.Value; got != 7 {
			t.Errorf("after remove ia: escaped inline ib margin-left = %v, want 7", got)
		}
	})
}

func compareFresh(t *testing.T, label string, doc *dom.Document, r *Resolver) {
	t.Helper()
	fresh := NewResolver(doc)
	doc.Walk(func(n *dom.Node) bool {
		if n.Type != dom.ElementNode {
			return true
		}
		got := r.Style(n)
		want := fresh.Style(n)
		if css.DiffStyles(got, want) != 0 {
			t.Errorf("%s: <%s id=%s> style differs from fresh resolver: got margin-left=%v padding-left=%v, want margin-left=%v padding-left=%v",
				label, n.LocalName, n.ID(), got.MarginLeft, got.PaddingLeft, want.MarginLeft, want.PaddingLeft)
		}
		return true
	})
}
