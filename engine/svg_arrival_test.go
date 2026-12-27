package engine

import (
	"testing"

	"browser/layout"
)

func TestNestedRasterArrival(t *testing.T) {
	t.Parallel()
	ds := &docState{p: &Page{}, tree: &layout.Tree{}}
	const u = "data:image/png;base64,AAAA"
	e := &imgEntry{url: u, state: imgLoading}
	ds.images = map[string]*imgEntry{u: e}
	provider{ds}.Image(nil, u)
	e.state = imgOK
	ds.imageArrived(e)
	if ds.loadGen == 0 || ds.resGen == 0 {
		t.Fatal("untracked image arrival left cached raster valid")
	}
}
