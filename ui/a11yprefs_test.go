package ui

import (
	"context"
	"image/color"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"browser/engine"
	"browser/platform"
	"browser/platform/headless"
)

func TestCaretBrowsingAndMediaPrefs(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<title>Caret</title><p>Hello caret</p>`))
	}))
	defer srv.Close()
	win := headless.New(800, 600)
	bch := make(chan *Browser, 1)
	done := make(chan error, 1)
	go func() {
		done <- run(Config{Window: win, Home: srv.URL + "/", Width: 800, Height: 530}, func(b *Browser) { bch <- b })
	}()
	b := <-bch
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) && !strings.HasPrefix(win.Title(), "Caret") {
		time.Sleep(20 * time.Millisecond)
	}
	// the active tab's page, read on the ui goroutine
	page := func() *engine.Page {
		ch := make(chan *engine.Page, 1)
		b.postUser(func() { ch <- b.cur().page })
		return <-ch
	}
	inPage := func(fn func(d *engine.Doc)) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if !page().Do(ctx, fn) {
			t.Fatal("Do failed")
		}
	}
	key := func(k string, m platform.Mods) {
		win.Inject(platform.KeyEvent{Key: k, Mods: m, Down: true})
		win.Inject(platform.KeyEvent{Key: k, Mods: m})
	}
	caret := func() string {
		s := "none"
		for i := 0; i < 100; i++ {
			inPage(func(d *engine.Doc) {
				if n, off, ok := d.CaretBrowsePos(); ok {
					s = n.Data + "@" + string(rune('0'+off))
				}
			})
			if s != "none" {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		return s
	}
	// F7 asks first, as Chrome: Escape keeps caret browsing off
	dialogTitle := func() string {
		ch := make(chan string, 1)
		b.postUser(func() {
			if d := b.cur().dialog; d != nil {
				ch <- d.title
			} else {
				ch <- ""
			}
		})
		return <-ch
	}
	waitDialog := func(want string) {
		t.Helper()
		for i := 0; i < 250 && dialogTitle() != want; i++ {
			time.Sleep(20 * time.Millisecond)
		}
		if got := dialogTitle(); got != want {
			t.Fatalf("dialog %q, want %q", got, want)
		}
	}
	key("F7", 0)
	waitDialog(caretDialogTitle)
	key("Escape", 0)
	waitDialog("")
	on := true
	inPage(func(d *engine.Doc) { on = d.CaretBrowsing() })
	if on {
		t.Fatal("caret browsing on after Cancel")
	}
	key("F7", 0)
	waitDialog(caretDialogTitle)
	key("Enter", 0) // Turn on
	waitDialog("")
	if got := caret(); got != "Hello caret@0" {
		t.Fatalf("caret after F7: %s", got)
	}
	key("ArrowRight", 0)
	time.Sleep(100 * time.Millisecond)
	if got := caret(); got != "Hello caret@1" {
		t.Errorf("caret after ArrowRight: %s", got)
	}
	// a new tab starts with caret browsing on
	key("t", accelMod())
	time.Sleep(200 * time.Millisecond)
	on = false
	inPage(func(d *engine.Doc) { on = d.CaretBrowsing() })
	if !on {
		t.Errorf("new tab without caret browsing")
	}
	// OS preference changes reach every tab
	b.post(func() { b.setMediaPrefs(engine.MediaPrefs{ReducedMotion: true, Contrast: "more"}) })
	var got engine.MediaPrefs
	for i := 0; i < 100; i++ {
		inPage(func(d *engine.Doc) { got = d.MediaPrefs() })
		if got.ReducedMotion {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !got.ReducedMotion || got.Contrast != "more" {
		t.Errorf("media prefs %+v", got)
	}
	key("q", accelMod())
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Ctrl+Q did not quit")
	}
}

func TestMediaPrefsFromPlatform(t *testing.T) {
	m := mediaPrefsFrom(platform.AccessibilityPrefs{ForcedColors: true, Contrast: "more",
		Palette: &platform.ForcedPalette{Canvas: color.RGBA{1, 2, 3, 255}}})
	if !m.ForcedColors || m.Palette == nil || m.Palette.Canvas.R != 1 || m.Contrast != "more" {
		t.Fatalf("%+v", m)
	}
}

func TestDesktopTextZoom(t *testing.T) {
	b := &Browser{scale: 1, w: 1280, h: 800}
	b.cfg.DPR = 1
	b.a11yp.text = 1.5
	for _, tc := range []struct{ display, want float64 }{{1, 1.5}, {1.25, 1.875}, {2, 3}, {2, 3}, {1, 1.5}, {8, 8}, {1, 1.5}} {
		b.rescale(tc.display)
		if b.scale != tc.want || math.Abs(b.cfg.DPR-tc.want) > 1e-6 {
			t.Fatalf("display %g: scale %g DPR %g, want %g", tc.display, b.scale, b.cfg.DPR, tc.want)
		}
	}
	b.a11yp.text = 0
	b.rescale(b.a11yp.display)
	if b.scale != 1 || b.cfg.DPR != 1 {
		t.Fatalf("reset: %g %g", b.scale, b.cfg.DPR)
	}
}

type textScaleWindow struct{ platform.Window }

func (textScaleWindow) ScaleFactor() float64 { return 1.25 }
func (textScaleWindow) ScaleWithText(display, text float64) float64 {
	return max(display, text)
}

func TestDesktopTextScaleWindows(t *testing.T) {
	h := startTabs(t, Config{}, true)
	a := h.b.app
	change := func(scale float64) {
		t.Helper()
		a.updateA11yPrefs(platform.AccessibilityPrefs{TextScale: scale})
		for _, b := range a.windows() {
			done := make(chan struct{})
			b.postUser(func() { close(done) })
			select {
			case <-done:
			case <-time.After(uiWait):
				t.Fatal("waiting for text scale update")
			}
		}
	}
	check := func(b *Browser, scale, zoom float64) {
		t.Helper()
		tabsOnUI(t, b, func() {
			if b.scale != scale || b.cfg.DPR != scale || math.Abs(b.cur().zoom-scale*zoom) > 1e-6 {
				t.Errorf("scale %g DPR %g tab zoom %g, want %g %g %g", b.scale, b.cfg.DPR, b.cur().zoom, scale, scale, scale*zoom)
			}
		})
	}
	change(1.5)
	check(h.b, 1.5, 1)
	var second *Browser
	var err error
	h.on(func() {
		a.newWin = func(string, int, int) (platform.Window, error) {
			return textScaleWindow{headless.New(800, 600)}, nil
		}
		second, err = h.b.openWindow(nil, nil)
	})
	if err != nil {
		t.Fatal(err)
	}
	check(second, 1.5, 1)
	waitUntil(t, "initial site zoom", func() bool {
		var ready bool
		tabsOnUI(t, second, func() { ready = second.cur().zoomSet })
		return ready
	})
	tabsOnUI(t, second, func() { second.zoom(1) })
	change(2)
	check(h.b, 2, 1)
	check(second, 2, 1.1)
	tabsOnUI(t, second, func() { second.rescale(1.75) })
	change(1)
	check(h.b, 1, 1)
	check(second, 1.75, 1.1)

	// A tab moved to a different display keeps the user's relative zoom.
	var dst *Browser
	tabsOnUI(t, second, func() {
		moved := second.cur()
		second.openNewTab()
		dst, err = second.openWindow(moved, nil)
	})
	if err != nil {
		t.Fatal(err)
	}
	check(dst, 1.25, 1.1)
}
