package layout

import (
	"slices"
	"testing"

	"browser/css"
)

func TestPaintOrderKids(t *testing.T) {
	item := func() *Box { return &Box{Style: css.InitialStyle()} }
	a, b, c, d := item(), item(), item(), item()
	a.Style.Order = -1
	b.abspos, b.Style.Order = true, 9
	d.Style.Order = 1
	for _, kind := range []boxKind{kindFlex, kindGrid} {
		parent := &Box{kind: kind, Kids: []*Box{a, b, c, d}}
		if got := paintOrderKids(parent); &got[0] != &parent.Kids[0] {
			t.Error("already ordered items were copied")
		}
		parent.Kids = []*Box{d, b, c, a}
		got := paintOrderKids(parent)
		if !slices.Equal(got, []*Box{a, b, c, d}) || !slices.Equal(parent.Kids, []*Box{d, b, c, a}) {
			t.Error("unstable paint order or changed document order")
		}
	}
}

func BenchmarkMessagePaintOrder(b *testing.B) {
	for _, name := range []string{"default", "ordered", "mixed"} {
		b.Run(name, func(b *testing.B) {
			parent := &Box{kind: kindFlex}
			for i := range 512 {
				child := &Box{Style: css.InitialStyle()}
				switch name {
				case "ordered":
					child.Style.Order = i / 8
				case "mixed":
					child.Style.Order = i % 8
				}
				parent.Kids = append(parent.Kids, child)
			}
			b.ReportAllocs()
			for b.Loop() {
				paintOrderKids(parent)
			}
		})
	}
}
