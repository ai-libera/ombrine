//go:build linux

package android

import (
	"image"
	"testing"
	"time"
)

func directWindow(t *testing.T, inProcess bool) (*Window, *fakeShell) {
	t.Helper()
	fd, sh := newSocketpairShell(t)
	c, err := dialFD(fd)
	if err != nil {
		t.Fatal(err)
	}
	w := &Window{c: c, visible: true, inProcess: inProcess, bufs: newMemfdPool()}
	if inProcess {
		resetRetainedMmapForTest(t)
		w.bufs = newMmapPool()
	}
	t.Cleanup(func() { w.bufs.close(); c.c.Close() })
	if err := w.allocLocked(32, 16); err != nil {
		t.Fatal(err)
	}
	closeFDs(sh.recv(gBuffers).fds)
	return w, sh
}

func readDamage(sh *fakeShell) (int, image.Rectangle) {
	d := newDec(sh.recv(gFrame).p)
	d.u32()
	return int(d.u32()), image.Rect(d.i32(), d.i32(), d.i32(), d.i32())
}

func TestPresentDirect(t *testing.T) {
	for _, inProcess := range []bool{false, true} {
		w, sh := directWindow(t, inProcess)
		img := image.NewRGBA(image.Rect(0, 0, 32, 16))
		img.Pix[0] = 42
		if err := w.Present(img, img.Rect); err != nil {
			t.Fatal(err)
		}
		readDamage(sh)
		page := image.Rect(0, 4, 32, 16)
		if err := w.PresentDirect(img, page, func(dst *image.RGBA) image.Rectangle {
			dst.Pix[4*dst.Stride] = 77
			return page
		}); err != nil {
			t.Fatal(err)
		}
		bi, r := readDamage(sh)
		pixels := w.bufs.pixelBuf(bi)
		if bi != 1 || r != page || pixels[0] != 42 || pixels[4*w.stride] != 77 {
			t.Errorf("inProcess=%v buffer %d damage %v chrome %d page %d", inProcess, bi, r, pixels[0], pixels[4*w.stride])
		}
	}
}

func TestPresentDirectDecline(t *testing.T) {
	w, sh := directWindow(t, true)
	img := image.NewRGBA(image.Rect(0, 0, 32, 16))
	page := image.Rect(0, 4, 32, 16)
	if err := w.PresentDirect(img, page, func(*image.RGBA) image.Rectangle { return image.Rectangle{} }); err != nil {
		t.Fatal(err)
	}
	if len(w.free) != numBuffers || w.damage[0] != img.Rect {
		t.Errorf("decline consumed buffer or damage: free=%d damage=%v", len(w.free), w.damage)
	}
	if err := w.Present(img, img.Rect); err != nil {
		t.Fatal(err)
	}
	if _, r := readDamage(sh); r != img.Rect {
		t.Errorf("stale frame sent before fallback: %v", r)
	}
}

func TestPresentDirectUnsent(t *testing.T) {
	for _, direct := range []bool{false, true} {
		w, sh := directWindow(t, false)
		img := image.NewRGBA(image.Rect(0, 0, 32, 16))
		chrome, page := image.Rect(0, 0, 32, 4), image.Rect(0, 4, 32, 16)
		w.visible = false
		if err := w.Present(img, chrome); err != nil {
			t.Fatal(err)
		}
		w.visible = true
		paint := func(dst *image.RGBA) image.Rectangle { return page }
		var err error
		if direct {
			err = w.PresentDirect(img, page, paint)
		} else {
			err = w.Present(img, page)
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, r := readDamage(sh); r != img.Rect {
			t.Errorf("direct=%v lost hidden chrome: %v", direct, r)
		}
		if err = w.Present(img, page); err != nil {
			t.Fatal(err)
		}
		if _, r := readDamage(sh); r != page {
			t.Errorf("resent old damage: %v", r)
		}
		// Both slots are outstanding. Dropping a direct frame must preserve its rows.
		if err = w.PresentDirect(img, page, func(*image.RGBA) image.Rectangle { t.Error("paint on timeout"); return page }); err != nil {
			t.Fatal(err)
		}
		w.free <- 0
		if err = w.Present(img, chrome); err != nil {
			t.Fatal(err)
		}
		if _, r := readDamage(sh); r != img.Rect {
			t.Errorf("lost timed-out page: %v", r)
		}
	}
}

func TestPresentDirectConcurrentResize(t *testing.T) {
	w, sh := directWindow(t, true)
	img := image.NewRGBA(image.Rect(0, 0, 32, 16))
	old := w.free
	<-old
	<-old
	w.damage = [numBuffers]image.Rectangle{}
	done := make(chan error, 1)
	go func() {
		done <- w.PresentDirect(img, img.Rect, func(*image.RGBA) image.Rectangle { t.Error("paint after generation change"); return img.Rect })
	}()
	deadline := time.Now().Add(2 * time.Second)
	for {
		w.mu.Lock()
		if !w.damage[0].Empty() {
			break
		}
		w.mu.Unlock()
		if time.Now().After(deadline) {
			t.Fatal("did not start presentation")
		}
		time.Sleep(time.Millisecond)
	}
	err := w.allocLocked(32, 8)
	w.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	old <- 0
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	parseIOSBuffers(t, sh.recv(gBuffers))
	if len(w.free) != numBuffers {
		t.Error("lost new generation buffer")
	}
}
