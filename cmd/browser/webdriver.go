package main

import (
	"context"
	"flag"
	"image"
	"image/color"
	"image/draw"
	"os"
	"os/signal"

	"browser/engine"
	"browser/internal/webdriver"
	"browser/platform"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

var webDriverMode = flag.Bool("webdriver", false, "serve local WebDriver on a random loopback port with a temporary profile (-headless for no window)")

func runWebDriver(headless bool) int {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	var err error
	if headless {
		err = webdriver.Serve(ctx, os.Stdout, nil)
	} else {
		platform.RunMain(func() {
			const title = "Ombrine - WebDriver"
			win, e := platform.Open(title, 1280, 828)
			if e != nil {
				err = e
				return
			}
			defer win.Close()
			go func() {
				for ev := range win.Events() {
					if _, ok := ev.(platform.CloseEvent); ok {
						break
					}
				}
				cancel()
			}()
			var prev *engine.Page
			var buf *image.RGBA
			err = webdriver.Serve(ctx, os.Stdout, func(p *engine.Page) {
				w, h := win.Size()
				if w <= 0 || h <= 28 || w > 8192 || h > 8192 || w*h > 16777216 {
					return
				}
				rect := image.Rect(0, 0, w, h)
				refresh := p != prev || buf == nil || buf.Rect != rect
				if refresh {
					prev = p
					buf = image.NewRGBA(rect)
					draw.Draw(buf, image.Rect(0, 0, w, 28), image.NewUniform(color.RGBA{255, 175, 32, 255}), image.Point{}, draw.Src)
					label := font.Drawer{Dst: buf, Src: image.Black, Face: basicfont.Face7x13, Dot: fixed.P(10, 18)}
					label.DrawString("WebDriver  |  Automated session")
				}
				if p != nil {
					p.ReadFrame(func(img *image.RGBA, dirty image.Rectangle) {
						if img == nil || !refresh && dirty.Empty() {
							return
						}
						xdraw.NearestNeighbor.Scale(buf, image.Rect(0, 28, w, h), img, img.Rect, draw.Src, nil)
						refresh = true
					})
				}
				if refresh && win.Present(buf, rect) != nil {
					cancel()
				}
			})
		})
	}
	if err != nil {
		warn(err)
		return 1
	}
	return 0
}
