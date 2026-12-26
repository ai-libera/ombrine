package dom_test

import (
	"testing"

	"browser/dom"
)

func TestIteratorRemovalDuringFilter(t *testing.T) {
	doc := parse("<body><a></a><b></b><i></i>")
	root := doc.Body()
	a, b, i := root.FirstChild, root.FirstChild.NextSibling, root.LastChild
	var it *dom.NodeIterator
	back := false
	it = doc.CreateNodeIterator(root, dom.ShowElement, func(n *dom.Node) (dom.FilterResult, error) {
		if n == b {
			if it.Reference != a {
				t.Fatal("candidate exposed before acceptance")
			}
			n.Remove()
		}
		if back && n == i {
			n.Remove()
			return dom.FilterReject, nil
		}
		return dom.FilterAccept, nil
	})
	for _, want := range []*dom.Node{root, a, b, i} {
		if got, err := it.NextNode(); got != want || err != nil {
			t.Fatalf("next: got %p, %v, want %p", got, err, want)
		}
		if want == b && (it.Reference != a || it.PointerBeforeReference) {
			t.Fatal("iterator did not stay after a")
		}
	}
	back = true
	if got, err := it.PreviousNode(); got != a || err != nil {
		t.Fatalf("previous after rejection: got %p, %v, want a", got, err)
	}
}

func TestIteratorAcceptRemovedPrevious(t *testing.T) {
	doc := parse("<body><a></a><b></b>")
	root := doc.Body()
	a, b := root.FirstChild, root.LastChild
	back := false
	it := doc.CreateNodeIterator(root, dom.ShowElement, func(n *dom.Node) (dom.FilterResult, error) {
		if back && n == a {
			n.Remove()
		}
		return dom.FilterAccept, nil
	})
	for range 3 {
		it.NextNode()
	}
	back = true
	it.PreviousNode()
	if got, err := it.PreviousNode(); got != a || err != nil || it.Reference != b || !it.PointerBeforeReference {
		t.Fatal("acceptance should return a but leave the cursor before b")
	}
	if got, err := it.PreviousNode(); got != root || err != nil {
		t.Fatal("lost predecessor after removing a")
	}
}
