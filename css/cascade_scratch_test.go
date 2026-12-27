package css

import "testing"

func TestCascadeContainerAllocs(t *testing.T) {
	e := NewEngine(nil)
	el := E("span", "")
	parent := e.Compute(E("div", ""), nil, nil, PseudoNone)
	build := func() { e.Compute(el, nil, parent, PseudoNone) }
	plain := testing.AllocsPerRun(100, build)
	e.Containers = &fakeContainers{}
	if got := testing.AllocsPerRun(100, build); got > plain {
		t.Fatalf("allocations per style with container host = %g, without = %g", got, plain)
	}
}

func TestCascadeContainerSizeChange(t *testing.T) {
	e := NewEngine(nil)
	e.SetSheets([]*Stylesheet{ParseStylesheet("div { container-type: size } span { width: 50cqw; height: 25cqh }", "", OriginAuthor)})
	child := E("span", "")
	root := E("div", "id=box", child)
	host := &fakeContainers{styles: map[*tElem]*ComputedStyle{}, sizes: map[string][2]float64{}}
	e.Containers = host
	parent := e.Compute(root, nil, nil, PseudoNone)
	host.styles[root] = parent
	for _, size := range [][2]float64{{400, 200}, {120, 480}, {400, 200}} {
		host.sizes["box"] = size
		cs := e.Compute(child, nil, parent, PseudoNone)
		if cs.Width.ResolvePx(0) != size[0]/2 || cs.Height.ResolvePx(0) != size[1]/4 {
			t.Fatalf("container %v gave width %v height %v", size, cs.Width, cs.Height)
		}
	}
}
