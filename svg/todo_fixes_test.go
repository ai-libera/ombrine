package svg

import (
	"image"
	"image/color"
	"strings"
	"sync"
	"testing"

	"browser/dom"
	"browser/gfx"
	"browser/internal/geom"
	"browser/resource"
	"browser/style"
)

// svgImageProvider serves SVG documents by URL, optionally returning a fresh
// parsed copy on each call (simulating non-pointer-identical lookups).
type svgImageProvider struct {
	resource.Null
	sources map[string]string
	docs    map[string]*dom.Document
	t       testing.TB
	calls   map[string]int
}

func (p *svgImageProvider) SVGImage(u string) (*dom.Document, bool) {
	if p.calls == nil {
		p.calls = map[string]int{}
	}
	p.calls[u]++
	if d, ok := p.docs[u]; ok {
		return d, true
	}
	if src, ok := p.sources[u]; ok {
		return parseAt(p.t, src, u), true
	}
	return nil, false
}

func TestSelfReferencingImageRendersNothing(t *testing.T) {
	// Case A: RenderDocument where SVGImage returns a fresh *dom.Document for
	// the same URL (with a background shape shifted so nested renders show up).
	selfSrc := `<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20">
		<rect x="0" y="0" width="10" height="20" fill="#00ff00"/>
		<image href="self.svg" x="20" y="0" width="20" height="20"/>
	</svg>`
	doc := parseAt(t, selfSrc, "http://a.test/self.svg")
	prov := &svgImageProvider{
		t:       t,
		sources: map[string]string{"http://a.test/self.svg": selfSrc},
	}
	img := RenderDocument(doc, 40, 20, prov)
	wantPx(t, img, 5, 10, lime, 0)  // own rect renders
	wantPx(t, img, 22, 10, none, 0) // self-referencing <image> must render nothing

	// Case B: Render() called directly on a standalone SVG document (not
	// RenderDocumentWith) with <image href="self.svg"> returning the same doc.
	provSame := &svgImageProvider{
		t:    t,
		docs: map[string]*dom.Document{"http://a.test/self.svg": doc},
	}
	dst := image.NewRGBA(image.Rect(0, 0, 40, 20))
	Render(gfx.NewCanvas(dst), doc.DocumentElement(), style.NewResolver(doc), provSame, geom.RectXYWH(0, 0, 40, 20))
	wantPx(t, dst, 5, 10, lime, 0)
	wantPx(t, dst, 22, 10, none, 0)

	// Case C: Mutual cycle a.svg -> b.svg -> a.svg with fresh copies.
	aSrc := `<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20">
		<rect x="0" y="0" width="10" height="20" fill="#ff0000"/>
		<image href="b.svg" x="20" y="0" width="20" height="20"/>
	</svg>`
	bSrc := `<svg xmlns="http://www.w3.org/2000/svg" width="20" height="20">
		<rect x="0" y="0" width="10" height="20" fill="#00ff00"/>
		<image href="a.svg" x="10" y="0" width="10" height="20"/>
	</svg>`
	docA := parseAt(t, aSrc, "http://a.test/a.svg")
	provCycle := &svgImageProvider{
		t: t,
		sources: map[string]string{
			"http://a.test/a.svg": aSrc,
			"http://a.test/b.svg": bSrc,
		},
	}
	imgC := RenderDocument(docA, 40, 20, provCycle)
	wantPx(t, imgC, 5, 10, red, 0)   // a.svg's own rect
	wantPx(t, imgC, 25, 10, lime, 0) // b.svg's own rect
	wantPx(t, imgC, 32, 10, none, 0) // b.svg's back-reference to a.svg must render nothing

	// Case D: Two sibling <image href="icon.svg"> elements both render.
	hostSrc := `<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20">
		<image href="icon.svg" x="0" y="0" width="20" height="20"/>
		<image href="icon.svg" x="20" y="0" width="20" height="20"/>
	</svg>`
	iconSrc := `<svg xmlns="http://www.w3.org/2000/svg" width="20" height="20"><rect width="20" height="20" fill="#00ff00"/></svg>`
	docHost := parseAt(t, hostSrc, "http://a.test/host.svg")
	provSib := &svgImageProvider{
		t:       t,
		sources: map[string]string{"http://a.test/icon.svg": iconSrc},
	}
	imgD := RenderDocument(docHost, 40, 20, provSib)
	wantPx(t, imgD, 10, 10, lime, 0)
	wantPx(t, imgD, 30, 10, lime, 0)
}

func TestExternalUseStylesheet(t *testing.T) {
	sprite := `<svg xmlns="http://www.w3.org/2000/svg">
		<style>
			.cls-1 { fill: #00ff00; }
			.cls-stop { stop-color: #00ff00; }
			.cls-override { fill: #0000ff; }
			.hidden { display: none; }
		</style>
		<defs>
			<linearGradient id="g"><stop offset="0" class="cls-stop"/><stop offset="1" class="cls-stop"/></linearGradient>
		</defs>
		<symbol id="icon" viewBox="0 0 20 20"><rect class="cls-1" width="20" height="20"/></symbol>
		<symbol id="ov" viewBox="0 0 20 20"><rect class="cls-override" fill="#ff0000" width="20" height="20"/></symbol>
		<symbol id="hid" viewBox="0 0 20 20"><rect class="hidden" fill="#ff0000" width="20" height="20"/></symbol>
		<symbol id="inh" viewBox="0 0 20 20"><rect width="20" height="20" fill="currentColor"/></symbol>
		<symbol id="grad" viewBox="0 0 20 20"><rect width="20" height="20" fill="url(#g)"/></symbol>
	</svg>`
	host := parseAt(t, `<svg xmlns="http://www.w3.org/2000/svg" width="100" height="20" color="#0000ff">
		<style>
			.cls-1 { fill: #ff0000; }
			rect { fill: #ff0000; }
		</style>
		<use id="u1" href="sprite.svg#icon" x="0" width="20" height="20"/>
		<use id="u2" href="sprite.svg#ov" x="20" width="20" height="20"/>
		<use id="u3" href="sprite.svg#hid" x="40" width="20" height="20"/>
		<use id="u4" href="sprite.svg#inh" x="60" width="20" height="20"/>
		<use id="u5" href="sprite.svg#grad" x="80" width="20" height="20"/>
	</svg>`, "http://a.test/page.svg")
	p := &extProvider{docs: map[string]*dom.Document{
		"http://a.test/sprite.svg": parseAt(t, sprite, "http://a.test/sprite.svg"),
	}}
	img := RenderDocument(host, 100, 20, p)
	wantPx(t, img, 10, 10, lime, 0)                        // external <style> .cls-1 wins; host rect/.cls-1 do not leak
	wantPx(t, img, 30, 10, color.NRGBA{0, 0, 255, 255}, 0) // external <style> beats external presentation attr
	wantPx(t, img, 50, 10, none, 0)                        // external <style> display: none respected
	wantPx(t, img, 70, 10, color.NRGBA{0, 0, 255, 255}, 0) // currentColor still inherits from host <use>
	wantPx(t, img, 90, 10, lime, 0)                        // external <style> applies to external gradient stops too

	// HitTestWith hits visible external <use> and skips hidden one.
	rs := style.NewResolver(host)
	vp := geom.RectXYWH(0, 0, 100, 20)
	if h := HitTestWith(host.DocumentElement(), rs, p, vp, geom.Pt(10, 10)); h != host.GetElementByID("u1") {
		t.Errorf("HitTestWith(u1) = %v, want u1", h)
	}
	if h := HitTestWith(host.DocumentElement(), rs, p, vp, geom.Pt(50, 10)); h != nil {
		t.Errorf("HitTestWith(hidden u3) = %v, want nil", h)
	}
}

func TestPathDataCacheIsolationAndConcurrency(t *testing.T) {
	doc := parseSVG(t, `<svg xmlns="http://www.w3.org/2000/svg" width="20" height="20">
		<path id="p" d="M0 0 L10 0 L10 10 L0 10 Z" fill="#00ff00"/>
	</svg>`)
	rs := style.NewResolver(doc)
	el := doc.GetElementByID("p")

	// Mutating the path returned by GeometryPath must not corrupt the cache.
	gp := GeometryPath(el, rs)
	if gp == nil {
		t.Fatal("GeometryPath returned nil")
	}
	gp.Transform(geom.Translate(100, 100))
	if b := BBox(el, rs); b.Min.X != 0 || b.Max.X != 10 {
		t.Errorf("cache corrupted after GeometryPath mutation: bbox = %v", b)
	}

	// Concurrent renders sharing cached paths must be race-free.
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				img := image.NewRGBA(image.Rect(0, 0, 20, 20))
				Render(gfx.NewCanvas(img), doc.DocumentElement(), nil, nil, geom.RectXYWH(0, 0, 20, 20))
				wantPx(t, img, 5, 5, lime, 0)
			}
		}()
	}
	wg.Wait()
}

func TestAnimatedBBoxAndCTM(t *testing.T) {
	doc := parseSVG(t, `<svg xmlns="http://www.w3.org/2000/svg" width="100" height="100">
		<g id="g"><animateTransform attributeName="transform" type="translate" from="0 0" to="30 40" dur="1s" fill="freeze"/>
			<rect id="r" x="0" y="0" width="10" height="10">
				<animate attributeName="width" from="10" to="50" dur="1s" fill="freeze"/>
			</rect>
		</g>
		<path id="p" d="M0 0 L10 0"><animate attributeName="d" from="M0 0 L10 0" to="M0 0 L100 0" dur="1s" fill="freeze"/></path>
	</svg>`)
	rs := style.NewResolver(doc)
	tl := NewTimeline()
	AttachTimeline(rs, tl)
	defer AttachTimeline(rs, nil)
	tl.Update(doc, 0)
	tl.Update(doc, 2)

	b := BBox(doc.GetElementByID("r"), rs)
	if b.W() != 50 {
		t.Errorf("animated BBox width = %v, want 50", b.W())
	}
	m := CTM(doc.GetElementByID("g"), rs)
	if m.E != 30 || m.F != 40 {
		t.Errorf("animated CTM translate = (%v, %v), want (30, 40)", m.E, m.F)
	}
	if l := TotalLength(doc.GetElementByID("p"), rs); l < 99 || l > 101 {
		t.Errorf("animated TotalLength = %v, want 100", l)
	}
}

func BenchmarkInlineSVGIcons(b *testing.B) {
	var sb strings.Builder
	sb.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="200" height="200">`)
	paths := []string{
		"M12 2C6.48 2 2 6.48 2 12s4.48 10 10 10 10-4.48 10-10S17.52 2 12 2zm-1 15l-5-5 1.41-1.41L11 14.17l7.59-7.59L20 8l-9 9z",
		"M10 20v-6h4v6h5v-8h3L12 3 2 12h3v8z",
		"M15.5 14h-.79l-.28-.27A6.471 6.471 0 0 0 16 9.5 6.5 6.5 0 1 0 9.5 16c1.61 0 3.09-.59 4.23-1.57l.27.28v.79l5 4.99L20.49 19l-4.99-5z",
		"M19 6.41L17.59 5 12 10.59 6.41 5 5 6.41 10.59 12 5 17.59 6.41 19 12 13.41 17.59 19 19 17.59 13.41 12z",
	}
	for i := 0; i < 200; i++ {
		sb.WriteString(`<path d="` + paths[i%len(paths)] + `" fill="#333"/>`)
	}
	sb.WriteString(`</svg>`)
	doc := parseSVG(b, sb.String())
	root := doc.DocumentElement()
	rs := style.NewResolver(doc)
	vp := geom.RectXYWH(0, 0, 200, 200)
	img := image.NewRGBA(image.Rect(0, 0, 200, 200))
	c := gfx.NewCanvas(img)
	// Warm style cache.
	Render(c, root, rs, nil, vp)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		Render(c, root, rs, nil, vp)
	}
}

func TestPathReuse(t *testing.T) {
	geometry := func(d string) *pathData {
		doc := parseSVG(t, `<svg xmlns="http://www.w3.org/2000/svg"><path id="p" d="`+d+`"/></svg>`)
		p := doc.GetElementByID("p")
		r := newRenderer(p, nil, nil)
		return r.shapeGeometry(&ctx{}, p, r.st.styleOf(p))
	}
	small := "M2 3L4 5"
	if geometry(small) != geometry(small) {
		t.Error("short paths were reparsed across renders")
	}
	large := "M2 3" + strings.Repeat("h1", 256)
	if geometry(large) == geometry(large) {
		t.Error("cached a path with more than 256 segments")
	}
}

func TestExternalStylerLimits(t *testing.T) {
	const src = `<svg xmlns="http://www.w3.org/2000/svg"><style>rect{fill:red}</style></svg>`
	host := parseSVG(t, src)
	rs := style.NewResolver(host)
	stopped := false
	rs.Engine.Interrupt = func() bool { return stopped }
	r := newRenderer(host.DocumentElement(), rs, nil)
	first := parseSVG(t, src)
	st := r.stylerFor(first)
	for i := 1; i < maxExternalStylers; i++ {
		if r.stylerFor(parseSVG(t, src)).r == nil {
			t.Fatalf("missing resolver %d", i)
		}
	}
	extra := parseSVG(t, src)
	for range 2 {
		if r.stylerFor(extra).r != nil {
			t.Error("constructed resolver beyond external document limit")
		}
	}
	if r.stylerFor(first) != st {
		t.Error("lost cached resolver at capacity")
	}
	stopped = true
	if st.r.Engine.Interrupt == nil || !st.r.Engine.Interrupt() {
		t.Error("external resolver ignored host interrupt")
	}
	stopped = false
	first.InterruptHook = func() bool { return true }
	if st.r.Engine.Interrupt == nil || !st.r.Engine.Interrupt() {
		t.Error("external resolver ignored document interrupt")
	}
}
