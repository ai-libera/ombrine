package ui

import (
	"image"
	"testing"
	"time"

	"browser/platform"
)

type directTestWindow struct {
	platform.Window
	size chan image.Point
	drop bool
	hz   float64
}

func (w *directTestWindow) RefreshRate() float64 { return w.hz }
func (w *directTestWindow) PresentDirect(base *image.RGBA, dirty image.Rectangle, paint func(*image.RGBA) image.Rectangle) error {
	if !w.drop {
		r := base.Rect
		if w.size != nil {
			r.Max = <-w.size
		}
		paint(image.NewRGBA(r))
	}
	return nil
}

func TestDirectPageGuards(t *testing.T) {
	h := startTouch(t, 400, 800, 1, true, Config{Home: "about:blank"})
	waitUntil(t, "phone frame", func() bool {
		ready := false
		h.call(func() {
			b := h.b
			pw, ph := b.pageSize()
			b.cur().page.ReadFrame(func(img *image.RGBA, _ image.Rectangle) {
				ready = b.buf != nil && img != nil && img.Rect == image.Rect(0, 0, pw, ph)
			})
		})
		return ready
	})
	h.call(func() {
		b := h.b
		old := b.win
		w := &directTestWindow{Window: old}
		b.tx.ovDirty = false
		b.win = w
		defer func() { b.win = old; b.dirtyPg = true }()
		try := func() bool {
			b.dirtyCh, b.dirtyPg = false, false
			b.pgRect = image.Rect(0, 0, b.w, b.h-b.ch)
			return b.tryDirectPagePresent(b.w, b.h)
		}
		if !try() {
			t.Error("control frame did not use direct writer")
			return
		}
		as := b.as
		b.as = &assistWin{open: true}
		if b.assistDev().Empty() || b.assistPageDevW() != 0 || try() {
			t.Error("idle phone Assistant sheet bypassed")
		}
		b.as = as
		b.tx.ovDirty = true
		if try() {
			t.Error("pending tab overlay bypassed")
		}
		b.tx.ovDirty = false
		b.tx.toast = "toast"
		if try() {
			t.Error("visible tab overlay bypassed")
		}
		b.tx.toast = ""
		b.ag.pill = true
		if try() {
			t.Error("pill bypassed")
		}
		b.ag.pill = false
		w.drop = true
		if !try() || !b.pgRect.Empty() {
			t.Error("dropped direct frame would present twice")
		}
		w.drop = false
		for _, sz := range []image.Point{{400, 500}, {300, 500}, {500, 900}} {
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Errorf("resize to %v panicked: %v", sz, r)
					}
				}()
				sizes := make(chan image.Point, 1)
				w.size = sizes
				go func() { sizes <- sz }()
				if try() {
					t.Errorf("accepted resized buffer %v", sz)
				}
			}()
		}
		w.size = nil
		b.h += 100
		b.buf = image.NewRGBA(image.Rect(0, 0, b.w, b.h))
		if try() {
			t.Error("accepted undersized page frame")
		}
		b.h -= 100
	})
}

func TestMobileRailTransitions(t *testing.T) {
	for _, pinch := range []bool{false, true} {
		g := newGestureRec(10)
		g.Feed(gev(platform.TouchStart, 0, 0, gp(0, 100, 200)))
		g.Feed(gev(platform.TouchMove, 10, -1, gp(0, 100, 160)))
		if g.rail != railY {
			t.Fatal("missing vertical rail")
		}
		x := 131.
		if pinch {
			g.Feed(gev(platform.TouchStart, 20, 1, gp(0, 100, 160), gp(1, 180, 160)))
			if g.rail != railNone {
				t.Error("pinch retained rail")
			}
			g.Feed(gev(platform.TouchEnd, 30, 1, gp(0, 105, 155), gp(1, 180, 160)))
			if g.x0 != 105 || g.y0 != 155 {
				t.Error("pan origin not reset")
			}
			x = 110
		}
		ev := g.Feed(gev(platform.TouchMove, 40, -1, gp(0, x, 155)))
		if len(ev) != 1 || ev[0].DX == 0 || g.rail != railNone {
			t.Errorf("pinch=%v horizontal motion lost: %v", pinch, ev)
		}
	}
}

func TestMobileFlingPacing(t *testing.T) {
	w := &directTestWindow{hz: 120}
	b := &Browser{win: w, scale: 1}
	if b.flingTargetInterval() != time.Second/120 {
		t.Error("wrong display interval")
	}
	w.hz = 0
	if b.flingTargetInterval() != time.Second/60 {
		t.Error("wrong fallback interval")
	}
	defer b.stopFling()
	step := make(chan struct{}, 2)
	scroll := func(dx, dy float64) {
		select {
		case step <- struct{}{}:
		default:
		}
	}
	b.startFling(0, 2000, scroll)
	first := b.tch.flingFrame
	b.startFling(0, 2000, scroll)
	if first == b.tch.flingFrame {
		t.Error("reused old fling wakeup channel")
	}
	b.notifyFlingFrame(4 * time.Millisecond)
	select {
	case <-step:
	case <-time.After(time.Second):
		t.Error("no fling step")
	}
}
