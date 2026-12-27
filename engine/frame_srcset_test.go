package engine

import "testing"

func TestInitialFrameSrcset(t *testing.T) {
	t.Parallel()
	tp := loadPage(t, `<iframe id=f style="width:100px"></iframe>`)
	var got, want string
	tp.do(func(d *Doc) {
		// Observe selection at commit, before a rendering step can repair
		// the child's viewport and hide an unnecessary download.
		ds := d.ds
		el := d.Document().GetElementByID("f")
		nav := &frameNav{cancel: func() {}}
		ds.frameNavs[el] = nav
		src := "<!doctype html>"
		ds.commitFrame(el, nav, parseSandbox(el), navRequest{srcdoc: &src}, nil, nil)
		child := ds.frames[el]
		img := imgSourceAttrs{hasSrcset: true, srcset: "small.png 200w, large.png 800w", sizes: "100vw"}
		got, _ = child.chooseImageSource(nil, img, ds.url)
		want, _ = child.chooseImageSource(nil, imgSourceAttrs{hasSrc: true, src: "small.png"}, ds.url)
	})
	if got == "" || got != want {
		t.Errorf("selected %q, want %q", got, want)
	}
}
