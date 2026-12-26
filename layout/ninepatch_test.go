package layout

import (
	"fmt"
	"image"
	"strings"
	"testing"

	"browser/gfx"
	"browser/internal/geom"
)

func cardPage(t testing.TB, count int) *page {
	var src strings.Builder
	src.WriteString(reset + "<style>div{position:absolute;background:#fff;border-radius:12px;box-shadow:0 4px 12px 2px #1238}</style>")
	for i := 0; i < count; i++ {
		fmt.Fprintf(&src, "<div style='left:%dpx;top:%dpx;width:%dpx;height:%dpx'></div>", 18+i%5*250, 18+i/5*160, 190+i%41, 104+i%23)
	}
	return layoutHTML(t, src.String(), 1280, 800)
}

func TestNinePatchCardReuse(t *testing.T) {
	p := cardPage(t, 25)
	paintWith(t, p, 1280, 800, geom.Identity, geom.RectXYWH(0, 0, 1280, 800))
	sc := paintCacheOf(p.tr.doc)
	t.Logf("%d entries, %d bytes", sc.lru.Len(), sc.bytes)
	if sc.lru.Len() != 2 || sc.bytes > 20000 {
		t.Fatal("expected one rounded fill and one compact shadow")
	}
}

func BenchmarkNinePatchCardScroll(b *testing.B) {
	p := cardPage(b, 200)
	img := image.NewRGBA(image.Rect(0, 0, 1280, 800))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		y := float64((i % 36) * 160)
		c := gfx.NewCanvas(img)
		c.SetTransform(geom.Translate(0, -y))
		p.tr.Paint(c, geom.RectXYWH(0, y, 1280, 800))
	}
	b.StopTimer()
	b.ReportMetric(float64(paintCacheOf(p.tr.doc).bytes), "cache-B")
}

func TestNinePatchPixels(t *testing.T) {
	defer func() { useShadowCache = true }()
	src := reset + `<style>div{position:absolute;background:#abe9;
 border-radius:4px 11px 6px 9px / 8px 7px 3px 12px;
 box-shadow:2px 3px 8px 2px #435a,-1px -2px 3px -1px red,inset -3px 2px 10px 1px #123b}</style>
 <div style="left:14.25px;top:15.5px;width:132.5px;height:90px"></div>
 <div style="left:166.25px;top:15.5px;width:202.5px;height:128px;background:#ffe"></div>
 <div style="left:29px;top:170px;width:300px;height:100px;transform:scale(1.1,.8)"></div>`
	comparePaint(t, src, func(on bool) { useShadowCache = on }, 0)
}

func TestNinePatchBudget(t *testing.T) {
	old := paintCacheBudget
	defer func() { paintCacheBudget = old }()
	paintCacheBudget = 16000
	p := layoutHTML(t, reset+"<div></div>", 100, 100)
	sc := paintCacheOf(p.tr.doc)
	c := gfx.NewCanvas(image.NewRGBA(image.Rect(0, 0, 100, 100)))
	painter := painter{t: p.tr, c: c}
	r := geom.RectXYWH(10, 10, 80, 80)
	for i := 0; i < 2000; i++ {
		if !painter.cachedRRect(r, gfx.CornerRadii{}, 1+float64(i)/1000, geom.Rect{}, nil) {
			t.Fatalf("patch %d rejected", i)
		}
		if sc.bytes > paintCacheBudget || sc.lru.Len() == 0 || len(sc.m) != sc.lru.Len() {
			t.Fatalf("after %d patches: %d bytes, %d entries", i+1, sc.bytes, len(sc.m))
		}
	}
	if got := TrimPaintCache(p.tr.doc, -1); got == 0 || sc.bytes != 0 {
		t.Fatal("patches not charged to paint cache")
	}
}
