package layout

import (
	"slices"
	"strings"
	"testing"

	"browser/internal/geom"
)

func messageBands(t testing.TB) *Tree {
	const row = `<div style="background:#eee;height:24px"><b>Kai</b> Hello <span>Jo</span></div>`
	tr := layoutHTML(t, strings.Repeat(row, 200), 800, 600).tr
	if !tr.ScrollLayerSplit() {
		t.Fatal("message list cannot be split")
	}
	return tr
}

func TestBandItemCapacity(t *testing.T) {
	tr := messageBands(t)
	checkBandCapacity(t, tr.BandItemsFor)
}

func TestLayerBandItemCapacity(t *testing.T) {
	checkBandCapacity(t, messageLayerBands(t))
}

func messageLayerBands(t testing.TB) func(float64, []int) ([]uint64, [][]BandItem) {
	tr := messageBands(t)
	layers, ok := tr.PaintLayers(geom.RectXYWH(0, 0, 800, 600), 0, 600)
	if !ok || len(layers) == 0 || layers[0].Viewport {
		t.Fatal("missing scrolling layer")
	}
	return func(height float64, bands []int) ([]uint64, [][]BandItem) {
		return tr.LayerBandItemsFor(layers[0], height, bands)
	}
}

func checkBandCapacity(t *testing.T, scan func(float64, []int) ([]uint64, [][]BandItem)) {
	bands := []int{1, 0, 1}
	hashes, first := scan(256, bands)
	again, next := scan(256, bands)
	if len(first) != len(bands) || len(next) != len(bands) || !slices.Equal(hashes, again) {
		t.Fatal("hashes changed")
	}
	for i, list := range first {
		if len(list) < 2 || !slices.Equal(list, next[i]) || &list[0] == &next[i][0] {
			t.Fatal("missing, changed or shared items")
		}
		if cap(next[i]) != len(list) {
			t.Errorf("band %d has capacity %d for %d items", i, cap(next[i]), len(list))
		}
	}
}

func BenchmarkChatBands(b *testing.B) {
	tr := messageBands(b)
	bands := []int{0, 1, 2, 3, 4, 5}
	b.ReportAllocs()
	for b.Loop() {
		tr.BandItemsFor(256, bands)
	}
}

func BenchmarkChatLayerBands(b *testing.B) {
	scan := messageLayerBands(b)
	bands := []int{0, 1, 2, 3, 4, 5}
	b.ReportAllocs()
	for b.Loop() {
		scan(256, bands)
	}
}
