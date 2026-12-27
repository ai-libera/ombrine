package ui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"browser/platform"
	"browser/platform/headless"
)

// rawTouchWin is a headless window on a touch screen.
type rawTouchWin struct {
	*headless.Window
	raw     atomic.Bool
	haptics atomic.Int32
}

func (w *rawTouchWin) SetTouchEvents(on bool)          { w.raw.Store(on) }
func (w *rawTouchWin) Haptic(kind platform.HapticKind) { w.haptics.Add(1) }

func startTouchUI(t *testing.T, page string) (*uiHarness, *rawTouchWin) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, page)
	}))
	t.Cleanup(srv.Close)
	tw := &rawTouchWin{Window: headless.New(800, 600)}
	h := &uiHarness{t: t, win: tw.Window, done: make(chan error, 1)}
	started := make(chan *Browser, 1)
	go func() {
		h.done <- run(Config{Window: tw, Home: srv.URL + "/", Width: 800, Height: 530, Scripting: true, Quiet: true},
			func(b *Browser) { started <- b })
	}()
	h.b = <-started
	t.Cleanup(h.quit)
	h.waitTitle("ready")
	return h, tw
}

// pagePt converts a page point (device px) to the window.
func (h *uiHarness) pagePt(x, y int) (float64, float64) {
	var o struct{ x, y int }
	h.call(func() { p := h.b.pageOrigin(); o.x, o.y = p.X, p.Y })
	return float64(x + o.x), float64(y + o.y)
}

func (h *uiHarness) touch(ph platform.TouchPhase, ms int64, changed int, pts ...platform.TouchPoint) {
	e := platform.TouchEvent{Phase: ph, Time: ms, Changed: changed, Points: pts}
	h.call(func() { h.b.handle(e) })
}

func waitTitleHas(h *uiHarness, sub string) string {
	h.t.Helper()
	var ti string
	waitUntil(h.t, "title with "+sub, func() bool { _, ti, _ = h.shown(); return strings.Contains(ti, sub) })
	return ti
}

const touchTestPage = `<!doctype html><meta name=viewport content="width=device-width"><title>ready</title><body style="margin:0">
<div id=a style="height:3000px">tall</div>
<div id=box style="position:absolute;left:0;top:0;width:300px;height:200px;overflow:auto"><div style="height:2000px"></div></div>
<script>var L=[];function log(s){L.push(s);document.title=L.join()}
a.addEventListener("click",function(e){log("click:"+e.pointerType)});
addEventListener("wheel",function(){log("wheel")});
addEventListener("scroll",function(){document.title="y"+Math.round(scrollY)+(L.length?","+L.join():"")});
box.addEventListener("touchmove",function(e){if(e.cancelable)e.preventDefault()},{passive:false});
document.addEventListener("contextmenu",function(){log("contextmenu")});</script>`

func TestTouchUIEnablesRawAndTaps(t *testing.T) {
	h, tw := startTouchUI(t, touchTestPage)
	if !tw.raw.Load() {
		t.Fatal("the ui did not ask for raw touch events")
	}
	x, y := h.pagePt(500, 300)
	h.touch(platform.TouchStart, 0, 0, gp(0, x, y))
	h.touch(platform.TouchEnd, 60, 0, gp(0, x, y))
	waitTitleHas(h, "click:touch")
}

func TestTouchUIDragScrollsWithoutWheel(t *testing.T) {
	h, _ := startTouchUI(t, touchTestPage)
	x, y := h.pagePt(500, 400)
	h.touch(platform.TouchStart, 0, 0, gp(0, x, y))
	for i := 1; i <= 10; i++ {
		h.touch(platform.TouchMove, int64(i*16), -1, gp(0, x, y-float64(i*20)))
	}
	h.touch(platform.TouchEnd, 400, 0, gp(0, x, y-200)) // stopped: no fling
	ti := waitTitleHas(h, "y200")
	time.Sleep(100 * time.Millisecond)
	if _, ti, _ = h.shown(); strings.Contains(ti, "wheel") || strings.Contains(ti, "click") {
		t.Errorf("title %q: a wheel event or click from a drag", ti)
	}
}

func TestTouchUIFling(t *testing.T) {
	h, _ := startTouchUI(t, touchTestPage)
	x, y := h.pagePt(500, 450)
	h.touch(platform.TouchStart, 0, 0, gp(0, x, y))
	for i := 1; i <= 6; i++ {
		h.touch(platform.TouchMove, int64(i*10), -1, gp(0, x, y-float64(i*30))) // 3000 px/s
	}
	h.touch(platform.TouchEnd, 65, 0, gp(0, x, y-195))
	// the fling goes on well past the finger's 195 px
	waitUntil(t, "fling", func() bool {
		_, ti, _ := h.shown()
		var n int
		fmt.Sscanf(ti, "y%d", &n)
		return n > 600
	})
}

func TestTouchUIPreventedNoScroll(t *testing.T) {
	h, _ := startTouchUI(t, touchTestPage)
	x, y := h.pagePt(100, 150) // over the box: its touchmove listener cancels
	h.touch(platform.TouchStart, 0, 0, gp(0, x, y))
	for i := 1; i <= 8; i++ {
		h.touch(platform.TouchMove, int64(i*16), -1, gp(0, x, y-float64(i*15)))
	}
	h.touch(platform.TouchEnd, 300, 0, gp(0, x, y-120))
	time.Sleep(300 * time.Millisecond)
	_, ti, _ := h.shown()
	var top string
	h.call(func() {})
	h.eval(`document.title="top"+box.scrollTop+","+Math.round(scrollY)`)
	waitUntil(t, "eval", func() bool { _, top, _ = h.shown(); return strings.HasPrefix(top, "top") })
	if top != "top0,0" {
		t.Errorf("a cancelled touchmove scrolled: %q (title before %q)", top, ti)
	}
}

// TestTouchUILongPressBlank: a long press fires contextmenu; on blank
// space it opens nothing (as in Chrome for Android; links, images and
// text: touchsel_test.go) and never clicks.
func TestTouchUILongPressBlank(t *testing.T) {
	h, tw := startTouchUI(t, touchTestPage)
	x, y := h.pagePt(500, 300)
	h.touch(platform.TouchStart, 0, 0, gp(0, x, y))
	ti := waitTitleHas(h, "contextmenu")
	h.touch(platform.TouchEnd, 900, 0, gp(0, x, y))
	time.Sleep(200 * time.Millisecond)
	open := true
	h.call(func() { open = h.b.fx.menu != nil })
	if open || tw.haptics.Load() != 0 {
		t.Errorf("a long press on blank space: menu %v, haptics %d", open, tw.haptics.Load())
	}
	if _, ti, _ = h.shown(); strings.Contains(ti, "click") {
		t.Errorf("a long press clicked: %q", ti)
	}
}

func TestTouchUIChromeTap(t *testing.T) {
	h, _ := startTouchUI(t, touchTestPage)
	var x, y float64
	h.call(func() {
		r := h.b.menuButtonRect()
		x, y = (r.Min.X+r.W()/2)*h.b.scale, (r.Min.Y+r.H()/2)*h.b.scale
	})
	h.touch(platform.TouchStart, 0, 0, gp(0, x, y))
	h.touch(platform.TouchEnd, 50, 0, gp(0, x, y))
	open := false
	h.call(func() { open = h.b.popupOpen() })
	if !open {
		t.Error("a tap on the menu button did not open the menu")
	}
}

func TestTouchUIDoubleTapZoom(t *testing.T) {
	h, _ := startTouchUI(t, `<!doctype html><title>ready</title><body style="margin:0">
<div style="height:3000px;width:1500px" onclick="document.title='click'+Date.now()"></div>`)
	var sc, lo, hi float64
	h.call(func() { sc, lo, hi = h.b.cur().page.PageScale() })
	if !(hi > lo && lo < 0.99) {
		t.Skipf("page not zoomable: scale %v in [%v, %v]", sc, lo, hi)
	}
	x, y := h.pagePt(300, 300)
	h.touch(platform.TouchStart, 0, 0, gp(0, x, y))
	h.touch(platform.TouchEnd, 50, 0, gp(0, x, y))
	h.touch(platform.TouchStart, 150, 0, gp(0, x+5, y))
	h.touch(platform.TouchEnd, 200, 0, gp(0, x+5, y))
	waitUntil(t, "double-tap zoom", func() bool {
		var s float64
		h.call(func() { s, _, _ = h.b.cur().page.PageScale() })
		return s > lo*1.5
	})
	time.Sleep(400 * time.Millisecond)
	if _, ti, _ := h.shown(); strings.HasPrefix(ti, "click") {
		t.Errorf("a double tap clicked: %q", ti)
	}
	// a single tap clicks after the double-tap delay
	h.touch(platform.TouchStart, 1000, 0, gp(0, x, y))
	h.touch(platform.TouchEnd, 1050, 0, gp(0, x, y))
	waitTitleHas(h, "click")
}

func TestTouchScrollEnd(t *testing.T) {
	for _, tc := range []struct {
		name  string
		x     int
		fling bool
	}{{"page", 500, false}, {"box", 100, false}, {"page-fling", 500, true}, {"box-fling", 100, true}} {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := startTouchUI(t, `<!doctype html><title>ready</title><body style="margin:0;height:6000px">
<div id="box" style="width:300px;height:420px;overflow:auto"><div style="height:6000px"></div></div>
<script>
var down=false, moves=0, ends=0, early=0;
document.addEventListener("touchstart",function(){down=true},{passive:true});
document.addEventListener("touchend",function(){down=false},{passive:true});
function show(){document.title=[moves,ends,early,scrollY+box.scrollTop].join(",")}
function watch(t){
 t.addEventListener("scroll",function(){moves++;show()});
 t.addEventListener("scrollend",function(){ends++;if(down)early++;show()});
}
watch(document);watch(box)
</script>`)
			x, y := h.pagePt(tc.x, 350)
			read := func() (moves, ends, early int, pos float64) {
				_, title, _ := h.shown()
				fmt.Sscanf(title, "%d,%d,%d,%f", &moves, &ends, &early, &pos)
				return
			}
			h.touch(platform.TouchStart, 0, 0, gp(0, x, y))
			for i := 1; i <= 5; i++ {
				h.touch(platform.TouchMove, int64(i*16), -1, gp(0, x, y-float64(i*20)))
				waitUntil(t, "scroll step", func() bool { m, _, _, _ := read(); return m >= i })
			}
			time.Sleep(180 * time.Millisecond)
			if m, e, d, _ := read(); e != 0 {
				t.Errorf("before release: %d scroll, %d scrollend (%d down)", m, e, d)
			}
			ms := int64(400)
			if tc.fling {
				ms = 85
			}
			h.touch(platform.TouchEnd, ms, 0, gp(0, x, y-100))
			waitUntil(t, "scrollend", func() bool { _, e, _, _ := read(); return e > 0 })
			m, e, d, p := read()
			if e != 1 || d != 0 || tc.fling && p < 400 {
				t.Fatalf("at end: %d scroll, %d scrollend (%d down), offset %g", m, e, d, p)
			}
			// A premature end can arrive after substantial momentum already.
			time.Sleep(120 * time.Millisecond)
			if moves, ends, _, _ := read(); moves != m || ends != 1 {
				t.Fatalf("after scrollend: %d more scroll events, %d ends", moves-m, ends)
			}
		})
	}
}
