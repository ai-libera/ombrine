package engine

import (
	"image"
	"image/color"
	"testing"

	"browser/dom"
)

type gpuPaintWindow struct {
	scriptWindow
	bitmap *image.RGBA
	gpu    int
}

func (w *gpuPaintWindow) WebGLGPUStatus() (int, int)         { return 1, w.gpu }
func (w *gpuPaintWindow) CanvasBitmap(*dom.Node) *image.RGBA { return w.bitmap }

func TestGPUCanvasDirectPaint(t *testing.T) {
	t.Parallel()
	s := newServer(t, map[string]string{"/": `<!doctype html><style>body{margin:0}canvas{display:block}</style><canvas width=800 height=600></canvas><div id="tail"></div>`})
	tp := newTestPage(t, false)
	tp.load(s.URL + "/")
	tp.do(func(d *Doc) {
		ds := d.ds
		p := ds.p
		w := &gpuPaintWindow{scriptWindow: ds.win, bitmap: image.NewRGBA(image.Rect(0, 0, 800, 600))}
		ds.win = w
		defer func() { ds.win = w.scriptWindow }()
		step := func(name string, gpu int, tiled bool, red byte) {
			w.gpu = gpu
			want := color.RGBA{R: red, A: 255}
			w.bitmap.SetRGBA(3, 4, want)
			before := p.tiles.stats.frames
			tileStep(t, d, name, tiled)
			if !tiled && (p.tiles.stats.frames != before || len(p.tiles.bands) != 0) {
				t.Errorf("%s: retained tiles for a full GPU repaint", name)
			}
			if got := p.frame.RGBAAt(3, 4); got != want {
				t.Errorf("%s: pixel %v, want %v", name, got, want)
			}
		}
		step("software", 0, true, 12)
		step("GPU", 1, false, 56)
		step("next frame", 1, false, 120)
		step("loss", 0, true, 0)
		d.Document().GetElementByID("tail").SetAttribute("style", "height:900px")
		step("scrollable", 1, true, 200)
	})
}
