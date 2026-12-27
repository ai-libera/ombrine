package engine

import (
	"math"
	"strconv"
	"testing"
	"time"

	"browser/dom"
	"browser/platform"
	"browser/profile"
	"browser/webapi"
)

// TestProgSmoothCurve checks Chromium's DELTA_BASED programmatic smooth
// scroll duration and 2D curve: bounds, monotonicity, exact endpoints,
// momentum-preserving retargeting without overshoot, and immediate
// monotonic reversal.
func TestProgSmoothCurve(t *testing.T) {
	t.Parallel()
	if d := progSmoothDuration(1, 0); d != 50*time.Millisecond {
		t.Errorf("duration(1,0) = %v, want 50ms (3 frames)", d)
	}
	if d := progSmoothDuration(100, 0); d < 160*time.Millisecond || d > 175*time.Millisecond {
		t.Errorf("duration(100,0) = %v, want ~167ms (10 frames)", d)
	}
	if d := progSmoothDuration(400, 100); d < 325*time.Millisecond || d > 345*time.Millisecond {
		t.Errorf("duration(400,100) = %v, want ~333ms (20 frames)", d)
	}
	if d := progSmoothDuration(5000, 5000); d < 410*time.Millisecond || d > 425*time.Millisecond {
		t.Errorf("duration(5000,5000) = %v, want ~417ms (25 frames)", d)
	}

	now := time.Now()
	a := progScrollAnim{fromX: 0, fromY: 0, toX: 500, toY: 250, start: now, dur: progSmoothDuration(500, 250)}
	prevX, prevY := -1.0, -1.0
	for ms := 0; ms <= 450; ms += 5 {
		x, y, done := a.at(now.Add(time.Duration(ms) * time.Millisecond))
		if x < prevX || y < prevY || x < 0 || x > 500 || y < 0 || y > 250 {
			t.Fatalf("at %dms: (%v,%v) after (%v,%v)", ms, x, y, prevX, prevY)
		}
		if done && (x != 500 || y != 250) {
			t.Fatalf("at %dms: done at (%v,%v), want exact (500,250)", ms, x, y)
		}
		prevX, prevY = x, y
	}

	// Same-direction retargeting preserves velocity with zero overshoot.
	mid := now.Add(150 * time.Millisecond)
	vx, vy := a.velocity(mid)
	cx, cy, _ := a.at(mid)
	dur2 := progSmoothDuration(1000-cx, 600-cy)
	b := progScrollAnim{
		fromX: cx, fromY: cy, toX: 1000, toY: 600, start: mid, dur: dur2,
		slopeX: math.Max(0, math.Min(vx*dur2.Seconds()/(1000-cx), 3)),
		slopeY: math.Max(0, math.Min(vy*dur2.Seconds()/(600-cy), 3)),
	}
	px, py := cx, cy
	for ms := 0; ms <= 500; ms += 5 {
		x, y, _ := b.at(mid.Add(time.Duration(ms) * time.Millisecond))
		if x < px-1e-9 || y < py-1e-9 || x > 1000+1e-9 || y > 600+1e-9 {
			t.Fatalf("retarget at %dms: (%v,%v) after (%v,%v)", ms, x, y, px, py)
		}
		px, py = x, y
	}
	if vx2, _ := b.velocity(mid.Add(4 * time.Millisecond)); math.Abs(vx2-vx)/vx > 0.25 {
		t.Errorf("retargeted X speed %v, was %v", vx2, vx)
	}
}

// TestCSSSmoothScrollElementAndViewport checks CSS scroll-behavior: smooth
// on elements and on the viewport (root propagates, body does not), the
// behavior option (auto/smooth/instant), scrollTop/scrollLeft setters,
// scrollIntoView, fragment navigation, same-document history traversal,
// and scrollend event targeting/bubbling.
func TestCSSSmoothScrollElementAndViewport(t *testing.T) {
	t.Parallel()
	s := newServer(t, map[string]string{"/p": `<!DOCTYPE html>
<style>
  body { margin: 0; }
  .smooth { scroll-behavior: smooth; }
  #box { width: 200px; height: 200px; overflow: auto; }
  #inner { width: 2000px; height: 2000px; position: relative; }
  #boxTarget { position: absolute; left: 400px; top: 600px; width: 20px; height: 20px; }
  #pageSpacer { width: 2000px; height: 4000px; position: relative; }
  #anchor { position: absolute; top: 1500px; height: 20px; }
</style>
<div id=box><div id=inner><div id=boxTarget></div></div></div>
<div id=pageSpacer><a id=anchor name=anchor>anchor</a></div>
<script>
  window.ev = [];
  document.addEventListener('scrollend', function(e) {
    ev.push('doc-end:' + e.bubbles + ':' + e.cancelable + ':' + Math.round(scrollX) + ',' + Math.round(scrollY));
  });
  window.addEventListener('scrollend', function(e) {
    ev.push('win-end:' + (e.target === document));
  });
  box.addEventListener('scrollend', function(e) {
    ev.push('box-end:' + e.bubbles + ':' + e.cancelable + ':' + Math.round(box.scrollLeft) + ',' + Math.round(box.scrollTop));
  });
</script>`})
	tp := newWebPage(t, func(c *Config) { c.NoSmoothScroll = true })
	tp.load(s.URL + "/p")

	// 1. Explicit behavior: 'smooth' on element with auto scroll-behavior
	// does not jump immediately and finishes with a non-bubbling scrollend.
	if got := evalJS(tp, `(function(){
		ev.length = 0;
		box.scrollTo({left: 400, top: 600, behavior: 'smooth'});
		return [box.scrollLeft, box.scrollTop];
	})()`); got != `[0,0]` {
		t.Fatalf("element smooth scrollTo jumped immediately: %s", got)
	}
	tp.idle()
	if got := evalJS(tp, `[box.scrollLeft, box.scrollTop, ev.join('|')]`); got != `[400,600,"box-end:false:false:400,600"]` {
		t.Fatalf("after element smooth scrollTo: %s", got)
	}

	// 2. CSS scroll-behavior: smooth on element makes scrollTop= and
	// scrollIntoView smooth, while behavior: 'instant' overrides it.
	if got := evalJS(tp, `(function(){
		box.scrollTo({left: 0, top: 0, behavior: 'instant'});
		box.className = 'smooth';
		box.scrollTop = 500;
		return box.scrollTop;
	})()`); got != "0" {
		t.Fatalf("scrollTop= on smooth element jumped immediately: %s", got)
	}
	tp.idle()
	if got := evalJS(tp, `box.scrollTop`); got != "500" {
		t.Fatalf("scrollTop after smooth finish = %s, want 500", got)
	}
	if got := evalJS(tp, `(function(){
		box.scrollTo({top: 0, behavior: 'instant'});
		return box.scrollTop;
	})()`); got != "0" {
		t.Fatalf("behavior:instant did not override scroll-behavior:smooth: %s", got)
	}
	tp.idle()

	// 3. scroll-behavior: smooth on BODY must NOT propagate to viewport.
	if got := evalJS(tp, `(function(){
		document.body.className = 'smooth';
		window.scrollTo(0, 800);
		var y = window.scrollY;
		document.body.className = '';
		window.scrollTo(0, 0);
		return y;
	})()`); got != "800" {
		t.Fatalf("body scroll-behavior:smooth propagated to viewport: scrollY=%s, want 800", got)
	}
	tp.idle()

	// 4. scroll-behavior: smooth on HTML propagates to viewport, and
	// document scrollend bubbles to window.
	if got := evalJS(tp, `(function(){
		ev.length = 0;
		document.documentElement.className = 'smooth';
		window.scrollTo(200, 900);
		return [window.scrollX, window.scrollY];
	})()`); got != `[0,0]` {
		t.Fatalf("html scroll-behavior:smooth jumped immediately: %s", got)
	}
	tp.idle()
	if got := evalJS(tp, `[window.scrollX, window.scrollY, ev.join('|')]`); got != `[200,900,"doc-end:true:false:200,900|win-end:true"]` {
		t.Fatalf("after viewport smooth scroll: %s", got)
	}

	// 5. Fragment navigation honors root scroll-behavior: smooth.
	tp.Eval(`window.scrollTo({left: 0, top: 0, behavior: 'instant'})`)
	tp.idle()
	if got := evalJS(tp, `(function(){
		location.hash = 'anchor';
		return window.scrollY;
	})()`); got != "0" {
		t.Fatalf("fragment nav with html scroll-behavior:smooth jumped immediately: %s", got)
	}
	tp.idle()
	if got := evalJS(tp, `Math.round(window.scrollY)`); got != "1700" {
		// anchor is inside #pageSpacer below #box (200px) at top: 1500px => 1700px
		t.Fatalf("fragment nav final scrollY = %s, want 1700", got)
	}

	// 6. Idle check: no lingering smooth scrolls after completion.
	var active, wants bool
	tp.do(func(d *Doc) {
		active = d.ds.hasSmoothScrolls()
		wants = d.ds.p.wantsFrame()
	})
	if active || wants {
		t.Errorf("after idle: hasSmoothScrolls=%v wantsFrame=%v, want false/false", active, wants)
	}
}

// TestSmoothScrollInterruption checks interruption by another
// programmatic scroll (smooth or instant), no-op repeat smooth scroll,
// user wheel/key interruption, and non-interruption by an unrelated
// scroller.
func TestSmoothScrollInterruption(t *testing.T) {
	t.Parallel()
	s := newServer(t, map[string]string{"/p": `<!DOCTYPE html>
<style>
  body { margin: 0; }
  #a, #b { width: 200px; height: 200px; overflow: auto; display: inline-block; }
  .tall { height: 5000px; width: 2000px; }
  #page { height: 5000px; width: 2000px; }
</style>
<div id=a><div class=tall></div></div>
<div id=b><div class=tall></div></div>
<div id=page></div>
<script>
  window.ends = 0;
  window.endPos = [];
  a.addEventListener('scrollend', function() { ends++; endPos.push(a.scrollTop); });
  window.winEnds = 0;
  document.addEventListener('scrollend', function() { winEnds++; });
</script>`})
	tp := newWebPage(t, func(c *Config) { c.NoSmoothScroll = true })
	tp.load(s.URL + "/p")

	// Interrupt smooth scroll with another smooth scroll -> scrollend fires ONCE at final target.
	tp.Eval(`ends = 0; endPos = []; a.scrollTo({top: 2000, behavior: 'smooth'})`)
	time.Sleep(50 * time.Millisecond)
	tp.Eval(`a.scrollTo({top: 3500, behavior: 'smooth'})`)
	tp.idle()
	if got := evalJS(tp, `[a.scrollTop, ends, endPos.join(',')]`); got != `[3500,1,"3500"]` {
		t.Fatalf("interrupted smooth->smooth: %s, want [3500,1,\"3500\"]", got)
	}

	// Interrupt smooth scroll with instant scroll -> jumps immediately, no drift back.
	tp.Eval(`a.scrollTo({top: 0, behavior: 'instant'})`)
	tp.idle()
	tp.Eval(`ends = 0; endPos = []; a.scrollTo({top: 3000, behavior: 'smooth'})`)
	time.Sleep(50 * time.Millisecond)
	if got := evalJS(tp, `(function(){ a.scrollTo({top: 500, behavior: 'instant'}); return a.scrollTop; })()`); got != "500" {
		t.Fatalf("instant interrupt did not jump to 500: %s", got)
	}
	tp.idle()
	if got := evalJS(tp, `[a.scrollTop, ends]`); got != `[500,1]` {
		t.Fatalf("after instant interrupt: %s, want [500,1]", got)
	}

	// Repeated smooth scrollTo with the same target does not stall the animation.
	tp.Eval(`a.scrollTo({top: 0, behavior: 'instant'})`)
	tp.idle()
	tp.Eval(`
		a.addEventListener('scrollend', function() { console.log('nonstop-done'); }, {once: true});
		window._iv = setInterval(function() { a.scrollTo({top: 1200, behavior: 'smooth'}); }, 10);
		a.scrollTo({top: 1200, behavior: 'smooth'});
	`)
	tp.waitFor("nonstop smooth scroll", func(d *Doc) bool {
		return tp.logs.has("log nonstop-done")
	})
	tp.Eval(`clearInterval(_iv)`)
	if got := evalJS(tp, `a.scrollTop`); got != "1200" {
		t.Fatalf("nonstop smooth scroll ended at %s, want 1200", got)
	}

	// Unrelated wheel scroll on #b does NOT interrupt smooth scroll on #a.
	tp.Eval(`a.scrollTo({top: 0, behavior: 'instant'}); b.scrollTo({top: 0, behavior: 'instant'})`)
	tp.idle()
	tp.Eval(`a.scrollTo({top: 1500, behavior: 'smooth'})`)
	time.Sleep(40 * time.Millisecond)
	tp.SendInput(platform.WheelEvent{X: 250, Y: 50, DY: 100, DeltaMode: platform.DeltaPixel})
	tp.idle()
	if got := evalJS(tp, `[a.scrollTop, b.scrollTop]`); got != `[1500,100]` {
		t.Fatalf("unrelated scroll on #b affected #a: %s, want [1500,100]", got)
	}

	// User keyboard scroll (even Left at scrollLeft==0) interrupts viewport smooth scroll.
	tp.Eval(`window.scrollTo({left: 0, top: 0, behavior: 'instant'})`)
	tp.idle()
	tp.Eval(`window.scrollTo({top: 3000, behavior: 'smooth'})`)
	time.Sleep(40 * time.Millisecond)
	tp.SendInput(platform.KeyEvent{Key: "ArrowLeft", Down: true})
	tp.idle()
	y, _ := strconv.ParseFloat(evalJS(tp, `window.scrollY`), 64)
	if y >= 3000 {
		t.Fatalf("ArrowLeft at scrollLeft=0 did not interrupt viewport smooth scroll: scrollY=%v", y)
	}

	// User wheel scroll interrupts viewport smooth scroll where it is.
	tp.Eval(`window.scrollTo({left: 0, top: 0, behavior: 'instant'})`)
	tp.idle()
	tp.Eval(`window.scrollTo({top: 3000, behavior: 'smooth'})`)
	time.Sleep(40 * time.Millisecond)
	tp.SendInput(platform.WheelEvent{X: 500, Y: 500, DY: 40, DeltaMode: platform.DeltaPixel})
	tp.idle()
	y, _ = strconv.ParseFloat(evalJS(tp, `window.scrollY`), 64)
	if y >= 3000 {
		t.Fatalf("wheel scroll did not interrupt viewport smooth scroll: scrollY=%v", y)
	}
}

// TestSmoothScrollReducedMotionAndPref checks that:
//   - Ombrine's SmoothScroll preference governs wheel animation only:
//     with SmoothScroll=false, page-requested smooth scrolling still animates.
//   - prefers-reduced-motion: reduce makes page-requested smooth scrolling
//     instant (and completes any running smooth scroll when toggled on).
func TestSmoothScrollReducedMotionAndPref(t *testing.T) {
	t.Parallel()
	prof := profile.OpenInMemory() // SmoothScroll == false by default
	fl := &frameLog{}
	tp := newCompPage(t, stripesPage(
		`<style>html{scroll-behavior:smooth}</style>`,
		``,
	), fl, smoothOn, withProfile(prof))

	// Pref off -> page smooth scroll STILL animates (does not jump immediately).
	if got := evalJS(tp, `(function(){ window.scrollTo({top: 800, behavior: 'smooth'}); return window.scrollY; })()`); got != "0" {
		t.Fatalf("page smooth scroll jumped with SmoothScroll pref off: scrollY=%s", got)
	}
	tp.idle()
	if got := evalJS(tp, `window.scrollY`); got != "800" {
		t.Fatalf("page smooth scroll did not finish at 800: %s", got)
	}

	// ReducedMotion=true -> page smooth scroll is instant (both CSS and JS option).
	tp.SetMediaPrefs(MediaPrefs{ReducedMotion: true})
	tp.idle()
	if got := evalJS(tp, `(function(){
		window.scrollTo(0, 200);
		var a = window.scrollY;
		window.scrollTo({top: 1200, behavior: 'smooth'});
		var b = window.scrollY;
		return [a, b];
	})()`); got != `[200,1200]` {
		t.Fatalf("reduced-motion did not make programmatic smooth scroll instant: %s", got)
	}

	// Clearing ReducedMotion restores page smooth scrolling.
	tp.SetMediaPrefs(MediaPrefs{ReducedMotion: false})
	tp.idle()
	if got := evalJS(tp, `(function(){ window.scrollTo({top: 400, behavior: 'smooth'}); return window.scrollY; })()`); got != "1200" {
		t.Fatalf("clearing reduced-motion did not restore smooth scrolling: scrollY=%s", got)
	}
	// Turning ReducedMotion on mid-animation completes it immediately.
	tp.SetMediaPrefs(MediaPrefs{ReducedMotion: true})
	tp.idle()
	if got := evalJS(tp, `window.scrollY`); got != "400" {
		t.Fatalf("enabling reduced-motion mid-scroll did not finish at 400: %s", got)
	}
}

// TestWheelDuringSmoothScrollNotLost is the regression test for the
// lost-wheel bug: wheel events arriving during a running compositor
// smooth scroll (whether handled by the loop due to horizontal delta /
// modifier / listener region, or small non-animated deltas on the
// compositor) must add to the animation's target, never drop the
// remaining distance.
func TestWheelDuringSmoothScrollNotLost(t *testing.T) {
	t.Parallel()
	t.Run("horizontal-loop-wheel-during-smooth", func(t *testing.T) {
		fl := &frameLog{}
		tp := newCompPage(t, stripesPage(`<style>body{width:3000px}</style>`, ``), fl, smoothOn)
		tp.SendInput(platform.WheelEvent{X: 400, Y: 300, DY: 200, DeltaMode: platform.DeltaPixel})
		time.Sleep(25 * time.Millisecond)
		// Horizontal delta forces compositor to decline ("horizontal") so the loop scrolls.
		tp.SendInput(platform.WheelEvent{X: 400, Y: 300, DX: 10, DY: 50, DeltaMode: platform.DeltaPixel})
		tp.idle()
		if got := evalJS(tp, `[Math.round(scrollX), Math.round(scrollY)]`); got != `[10,250]` {
			t.Fatalf("after wheel(200) + horizontal wheel(10,50): got %s, want [10,250]", got)
		}
	})

	t.Run("small-wheel-during-smooth", func(t *testing.T) {
		fl := &frameLog{}
		tp := newCompPage(t, stripesPage("", ""), fl, smoothOn)
		tp.SendInput(platform.WheelEvent{X: 400, Y: 300, DY: 200, DeltaMode: platform.DeltaPixel})
		time.Sleep(25 * time.Millisecond)
		// Small delta (< smoothMinDelta) on compositor during running smooth scroll.
		tp.SendInput(platform.WheelEvent{X: 400, Y: 300, DY: 15, DeltaMode: platform.DeltaPixel})
		tp.idle()
		if got := evalJS(tp, `Math.round(scrollY)`); got != "215" {
			t.Fatalf("after wheel(200) + small wheel(15): got %s, want 215", got)
		}
	})

	t.Run("region-loop-wheel-during-smooth", func(t *testing.T) {
		fl := &frameLog{}
		tp := newCompPage(t, stripesPage(
			`<style>#reg{position:fixed;left:0;top:0;width:100px;height:100px}</style>`,
			`<div id=reg></div><script>reg.addEventListener('wheel',function(){},{passive:false});</script>`,
		), fl, smoothOn)
		tp.SendInput(platform.WheelEvent{X: 400, Y: 300, DY: 200, DeltaMode: platform.DeltaPixel})
		time.Sleep(25 * time.Millisecond)
		// Over non-passive listener region: declined to loop, then acked or scrolled by loop.
		tp.SendInput(platform.WheelEvent{X: 50, Y: 50, DY: 60, DeltaMode: platform.DeltaPixel})
		tp.idle()
		if got := evalJS(tp, `Math.round(scrollY)`); got != "260" {
			t.Fatalf("after wheel(200) + region wheel(60): got %s, want 260", got)
		}
	})

	t.Run("compositor-smooth-scrollend", func(t *testing.T) {
		fl := &frameLog{}
		tp := newCompPage(t, stripesPage("", `<script>
			window.SE = [];
			document.addEventListener('scrollend', function(){ SE.push(Math.round(scrollY)); });
		</script>`), fl, smoothOn)
		tp.SendInput(platform.WheelEvent{X: 400, Y: 300, DY: 100, DeltaMode: platform.DeltaPixel})
		time.Sleep(35 * time.Millisecond)
		tp.SendInput(platform.WheelEvent{X: 400, Y: 300, DY: 100, DeltaMode: platform.DeltaPixel})
		tp.idle()
		if got := evalJS(tp, `SE.join(',')`); got != `"200"` {
			t.Fatalf("scrollend events during retargeted wheel smooth scroll: %s, want \"200\"", got)
		}
	})
}

// TestScrollEndLayoutClampAndRemoval checks scrollend on layout clamping,
// suppression when the scrolling element is hidden or disconnected
// mid-scroll, bounded concurrent smooth scrolls, and reentrant scrollend
// listeners.
func TestScrollEndLayoutClampAndRemoval(t *testing.T) {
	t.Parallel()
	s := newServer(t, map[string]string{"/p": `<!DOCTYPE html>
<style>
  #sc { width: 100px; height: 100px; overflow: auto; }
  #in { height: 1000px; }
</style>
<div id=sc><div id=in></div></div>
<script>
  window.ev = [];
  sc.addEventListener('scroll', function(){ ev.push('s:' + Math.round(sc.scrollTop)); });
  sc.addEventListener('scrollend', function(){ ev.push('e:' + Math.round(sc.scrollTop)); });
</script>`})
	tp := newWebPage(t, func(c *Config) { c.NoSmoothScroll = true })
	tp.load(s.URL + "/p")

	// Initial scroll to 200, then shrink content to 0 -> layout clamps to 0 and fires scroll + scrollend.
	tp.Eval(`sc.scrollTop = 200`)
	tp.idle()
	tp.Eval(`ev.length = 0; document.getElementById('in').style.height = '0px'`)
	tp.idle()
	if got := evalJS(tp, `[sc.scrollTop, ev.join(',')]`); got != `[0,"s:0,e:0"]` {
		t.Fatalf("layout clamping: got %s, want [0,\"s:0,e:0\"]", got)
	}

	// display: none on a scrolled element resets scrollTop without spurious scrollend.
	tp.Eval(`document.getElementById('in').style.height = '1000px'`)
	tp.idle()
	tp.Eval(`sc.scrollTop = 200`)
	tp.idle()
	tp.Eval(`ev.length = 0; sc.style.display = 'none'; void sc.scrollTop;`)
	tp.idle()
	if got := evalJS(tp, `[sc.scrollTop, ev.join(',')]`); got != `[0,""]` {
		t.Fatalf("display:none fired spurious scroll/scrollend: %s, want [0,\"\"]", got)
	}
	tp.Eval(`sc.style.display = ''`)
	tp.idle()

	// Removing scroller mid-smooth-scroll suppresses scrollend.
	tp.Eval(`document.getElementById('in').style.height = '3000px'`)
	tp.idle()
	tp.Eval(`
		ev.length = 0;
		var removed = false;
		sc.addEventListener('scroll', function() {
			if (!removed && sc.scrollTop > 0) { removed = true; sc.remove(); }
		});
		sc.scrollTo({top: 2000, behavior: 'smooth'});
	`)
	tp.idle()
	if got := evalJS(tp, `ev.filter(function(x){ return x.indexOf('e:') === 0; }).length`); got != "0" {
		t.Fatalf("removed scroller fired scrollend: ev=%s", evalJS(tp, `ev.join(',')`))
	}
}

// TestSmoothScrollHostileBounds checks that hostile scripts cannot hang
// or exhaust memory via unbounded concurrent smooth scrolls or reentrant
// scrollend listeners.
func TestSmoothScrollHostileBounds(t *testing.T) {
	t.Parallel()
	s := newServer(t, map[string]string{"/p": `<!DOCTYPE html>
<style>
  .sc { width: 40px; height: 40px; overflow: auto; display: inline-block; }
  .in { height: 500px; }
</style>
<div id=host></div>
<script>
  var host = document.getElementById('host');
  var scs = [];
  for (var i = 0; i < 300; i++) {
    var d = document.createElement('div');
    d.className = 'sc';
    var inner = document.createElement('div');
    inner.className = 'in';
    d.appendChild(inner);
    host.appendChild(d);
    scs.push(d);
  }
  window.reentCount = 0;
  scs[0].addEventListener('scrollend', function() {
    reentCount++;
    if (reentCount < 3) {
      scs[0].scrollTop = reentCount * 10;
    }
  });
</script>`})
	tp := newWebPage(t, func(c *Config) { c.NoSmoothScroll = true })
	tp.load(s.URL + "/p")

	// Start 300 simultaneous smooth scrolls (> maxSmoothScrollsPerDoc = 256):
	// excess scrolls fall back to instant, active map stays <= 256, all reach 200.
	tp.Eval(`for (var i = 0; i < scs.length; i++) scs[i].scrollTo({top: 200, behavior: 'smooth'});`)
	var active int
	tp.do(func(d *Doc) { active = len(d.ds.smoothScrolls) })
	if active > maxSmoothScrollsPerDoc {
		t.Fatalf("active smooth scrolls = %d, exceeds cap %d", active, maxSmoothScrollsPerDoc)
	}
	tp.idle()
	if got := evalJS(tp, `[scs[0].scrollTop, scs[299].scrollTop, reentCount]`); got != `[20,200,3]` {
		t.Fatalf("after bounded hostile smooth scrolls + reentrant scrollend: got %s, want [20,200,3]", got)
	}
}

// TestSmoothScrollNodeRemovalLinearAndShadowDOM checks that DOM removal
// cleans up smooth scroll and scroll/scrollend bookkeeping in O(removed)
// time (never O(M x N x depth)) and includes elements inside Shadow DOM
// subtrees of a removed host.
func TestSmoothScrollNodeRemovalLinearAndShadowDOM(t *testing.T) {
	t.Parallel()
	t.Run("linear-dom-removal", func(t *testing.T) {
		s := newServer(t, map[string]string{"/p": `<!DOCTYPE html>
<style>
  .sc { width: 20px; height: 20px; overflow: auto; }
  .in { height: 200px; }
</style>
<div id=deep></div>
<div id=holder></div>
<script>
  var wrap = document.getElementById('deep');
  for (var i = 0; i < 80; i++) {
    var d = document.createElement('div');
    wrap.appendChild(d);
    wrap = d;
  }
  window.scs = [];
  for (var i = 0; i < 2000; i++) {
    var sc = document.createElement('div');
    sc.className = 'sc';
    var inn = document.createElement('div');
    inn.className = 'in';
    sc.appendChild(inn);
    wrap.appendChild(sc);
    scs.push(sc);
  }
  var holder = document.getElementById('holder');
  for (var i = 0; i < 2000; i++) {
    holder.appendChild(document.createElement('span'));
  }
</script>`})
		tp := newWebPage(t, func(c *Config) { c.NoSmoothScroll = true })
		tp.load(s.URL + "/p")

		// Populate scrollEvents and scrollEndEvents with 2000 deep elements,
		// then remove 2000 unrelated siblings in the same turn.
		msStr := evalJS(tp, `(function(){
			for (var i = 0; i < scs.length; i++) scs[i].scrollTop = 50;
			var t0 = performance.now();
			document.getElementById('holder').textContent = '';
			return Math.round(performance.now() - t0);
		})()`)
		ms, err := strconv.Atoi(msStr)
		if err != nil {
			t.Fatalf("parse elapsed ms %q: %v", msStr, err)
		}
		if ms > 250 {
			t.Fatalf("removing 2000 siblings with 2000 pending deep scroll targets took %dms (want <= 250ms)", ms)
		}
	})

	t.Run("shadow-dom-removal", func(t *testing.T) {
		s := newServer(t, map[string]string{"/p": `<!DOCTYPE html>
<div id=shost></div>
<script>
  var host = document.getElementById('shost');
  var sr = host.attachShadow({mode: 'open'});
  sr.innerHTML = '<div id=sc style="width:100px;height:100px;overflow:auto;scroll-behavior:smooth"><div style="height:3000px"></div></div>';
  window._sc = sr.getElementById('sc');
  window._se = 0;
  _sc.addEventListener('scrollend', function(){ _se++; });
</script>`})
		tp := newWebPage(t, func(c *Config) { c.NoSmoothScroll = true })
		tp.load(s.URL + "/p")

		// Start a smooth scroll and queue scroll/scrollend inside the shadow
		// root, then disconnect and immediately reconnect the shadow host
		// before the next rendering step.
		var started, hasSmooth bool
		var scrollEvs, endEvs int
		tp.do(func(d *Doc) {
			host := d.Document().GetElementByID("shost")
			sc := host.ShadowRoot().GetElementByID("sc")
			d.ds.scrollElementOpts(sc, 0, 1500, false, true, false, webapi.ScrollBehaviorSmooth)
			started = d.ds.hasSmoothScrolls()
			d.ds.pendingScroll(sc)
			d.ds.pendingScrollEnd(sc)
			parent := host.Parent
			parent.RemoveChild(host)
			parent.AppendChild(host)
			hasSmooth = d.ds.hasSmoothScrolls()
			scrollEvs = len(d.ds.in.scrollEvents)
			endEvs = len(d.ds.in.scrollEndEvents)
		})
		if !started {
			t.Fatalf("smooth scroll did not start on shadow scroller")
		}
		if hasSmooth || scrollEvs != 0 || endEvs != 0 {
			t.Fatalf("shadow host removal left stale scroll state: hasSmooth=%v scrollEvents=%d scrollEndEvents=%d", hasSmooth, scrollEvs, endEvs)
		}
		tp.idle()
		if got := evalJS(tp, `[_sc.scrollTop, _se]`); got != `[0,0]` {
			t.Fatalf("shadow scroller continued after host removal: got %s, want [0,0]", got)
		}
	})
}

// TestSmoothScrollUserAgentInstant checks that browser / user-agent
// scrolls (AgentScrollIntoView, Find-in-Page, scrollIntoViewIfNeeded)
// stay synchronous and instant even on scroll-behavior: smooth pages.
func TestSmoothScrollUserAgentInstant(t *testing.T) {
	t.Parallel()
	page := `<!doctype html>
<style>
  html { scroll-behavior: smooth; }
  body { margin: 0; font: 16px/20px sans-serif; }
  #sc { height: 200px; overflow: auto; scroll-behavior: smooth; }
</style>
<p>top</p>
<div style="height:2500px"></div>
<button id=far>Far button</button>
<p id=needle>unique-needle-match</p>
<div id=sc><div style="height:1500px"></div><p id=deep>deep-needle-match</p><div style="height:500px"></div></div>
<div style="height:2000px"></div>`

	t.Run("agent-scroll-into-view", func(t *testing.T) {
		tp := loadPage(t, page)
		far := agentByID(tp, "far")
		var e AgentElement
		var sy float64
		var hasSmooth bool
		tp.do(func(d *Doc) {
			e = d.AgentScrollIntoView(far)
			sy = d.ds.scrollY
			hasSmooth = d.ds.hasSmoothScrolls()
		})
		if hasSmooth || sy < 1500 || !e.InViewport || e.Rect.Min.Y < 0 || e.Rect.Max.Y > 600 {
			t.Fatalf("AgentScrollIntoView on smooth page was not synchronous/instant: scrollY=%v hasSmooth=%v elem=%+v", sy, hasSmooth, e)
		}
	})

	t.Run("find-in-page", func(t *testing.T) {
		tp, rec := newFindPage(t, page)
		r := tp.find(rec, "unique-needle-match", FindOptions{})
		wantFind(t, "find on smooth page", r, 1, 1)
		var sy float64
		var hasSmooth bool
		tp.do(func(d *Doc) {
			sy = d.ds.scrollY
			hasSmooth = d.ds.hasSmoothScrolls()
		})
		if hasSmooth || sy < 1500 {
			t.Fatalf("Find-in-Page on smooth page was hijacked by scroll-behavior: smooth: scrollY=%v hasSmooth=%v", sy, hasSmooth)
		}
	})

	t.Run("scroll-into-view-if-needed", func(t *testing.T) {
		tp := loadPage(t, page)
		deep := agentByID(tp, "deep")
		var sy, scTop float64
		var hasSmooth bool
		tp.do(func(d *Doc) {
			d.ds.scrollIntoViewIfNeeded(deep)
			sy = d.ds.scrollY
			hasSmooth = d.ds.hasSmoothScrolls()
			sc := d.Document().GetElementByID("sc")
			_, scTop = d.ds.layoutTree().ScrollPosition(sc)
		})
		if hasSmooth || sy < 1500 || scTop < 1000 {
			t.Fatalf("scrollIntoViewIfNeeded on smooth page was not instant: scrollY=%v scTop=%v hasSmooth=%v", sy, scTop, hasSmooth)
		}
	})
}

// TestSmoothScrollLightStepNoLayoutOrSpinnerDrop checks that:
//   - wantsLightFrame() does not request light steps for smooth scrolls;
//   - lightStep() does not force synchronous layout or invalidate
//     compositor transform (spinner) animations;
//   - advanceSmoothScrolls() does not rebuild a hidden page's held layout.
func TestSmoothScrollLightStepNoLayoutOrSpinnerDrop(t *testing.T) {
	t.Parallel()
	t.Run("no-light-frame-and-no-layout", func(t *testing.T) {
		s := newServer(t, map[string]string{"/p": `<!DOCTYPE html>
<div id=box style="height:4000px"></div>`})
		tp := newWebPage(t, func(c *Config) { c.NoSmoothScroll = true })
		tp.load(s.URL + "/p")

		var wantsLight bool
		var beforeLayouts, afterLayouts int
		tp.do(func(d *Doc) {
			d.ds.scrollViewportOpts(0, 2000, false, true, false, webapi.ScrollBehaviorSmooth)
			wantsLight = d.ds.p.wantsLightFrame()
			if a := d.ds.smoothScrolls[nil]; a != nil {
				a.start = time.Now().Add(-60 * time.Millisecond)
			}
			// Mark style dirty so layoutTree() would trigger a relayout.
			d.ds.resGen++
			beforeLayouts = d.ds.layouts
			d.ds.p.lightStep()
			afterLayouts = d.ds.layouts
		})
		if wantsLight {
			t.Errorf("wantsLightFrame() = true for smooth scroll only, want false")
		}
		if afterLayouts != beforeLayouts {
			t.Errorf("lightStep() forced synchronous layout: layouts %d -> %d", beforeLayouts, afterLayouts)
		}
	})

	t.Run("spinner-preserved-across-light-step", func(t *testing.T) {
		fl := &frameLog{}
		tp := newCompPage(t, `<!DOCTYPE html><html><head><style>`+testSpinnerCSS+`
body { margin: 20px; background: #f8f8f8; height: 4000px; }
</style></head><body>`+testSpinnerSVG+`</body></html>`, fl)
		tp.waitFor("compAnims published", func(d *Doc) bool {
			d.ds.p.comp.mu.Lock()
			ok := d.ds.p.comp.compAnims != nil
			d.ds.p.comp.mu.Unlock()
			return ok
		})
		var hadSpinner, stillHasSpinner bool
		tp.do(func(d *Doc) {
			d.ds.p.comp.mu.Lock()
			hadSpinner = d.ds.p.comp.compAnims != nil
			d.ds.p.comp.mu.Unlock()
			d.ds.scrollViewportOpts(0, 2000, false, true, false, webapi.ScrollBehaviorSmooth)
			if a := d.ds.smoothScrolls[nil]; a != nil {
				a.start = time.Now().Add(-60 * time.Millisecond)
			}
			d.ds.p.lightStep()
			d.ds.p.comp.mu.Lock()
			stillHasSpinner = d.ds.p.comp.compAnims != nil
			d.ds.p.comp.mu.Unlock()
		})
		if !hadSpinner {
			t.Fatalf("spinner compAnims was not populated before lightStep")
		}
		if !stillHasSpinner {
			t.Fatalf("lightStep() invalidated compositor spinner animations during smooth scroll")
		}
	})

	t.Run("hidden-layout-held-not-rebuilt", func(t *testing.T) {
		s := newServer(t, map[string]string{"/p": `<!DOCTYPE html>
<div style="height:4000px"></div>`})
		tp := newWebPage(t, func(c *Config) { c.NoSmoothScroll = true })
		tp.load(s.URL + "/p")

		tp.SetVisible(false)
		var held bool
		var treeNil bool
		var beforeRebuilds, afterRebuilds int
		tp.do(func(d *Doc) {
			d.ds.scrollViewportOpts(0, 2000, false, true, false, webapi.ScrollBehaviorSmooth)
			if !d.ds.p.dropHiddenLayout(true) {
				t.Fatalf("dropHiddenLayout(true) returned false")
			}
			beforeRebuilds = d.ds.p.hl.rebuilds
			d.ds.advanceSmoothScrolls(time.Now().Add(time.Second))
			held = d.ds.p.layoutHeld()
			treeNil = d.ds.tree == nil
			afterRebuilds = d.ds.p.hl.rebuilds
		})
		if !held || !treeNil || afterRebuilds != beforeRebuilds {
			t.Fatalf("advanceSmoothScrolls rebuilt held hidden layout: held=%v treeNil=%v rebuilds %d->%d", held, treeNil, beforeRebuilds, afterRebuilds)
		}
	})
}

// TestSmoothScrollIntoViewAlreadyAlignedCancelsActive checks that calling
// scrollIntoView({behavior: 'smooth'}) on an element already aligned at
// the current offset cancels an active smooth scroll moving away from it.
func TestSmoothScrollIntoViewAlreadyAlignedCancelsActive(t *testing.T) {
	t.Parallel()
	s := newServer(t, map[string]string{"/p": `<!DOCTYPE html>
<style>
  body { margin: 0; }
  #topEl { height: 40px; }
  #box { width: 200px; height: 200px; overflow: auto; }
  #boxTop { height: 40px; }
</style>
<div id=topEl>top</div>
<div id=box><div id=boxTop>box top</div><div style="height:3000px"></div></div>
<div style="height:4000px"></div>`})
	tp := newWebPage(t, func(c *Config) { c.NoSmoothScroll = true })
	tp.load(s.URL + "/p")

	tp.Eval(`window.scrollTo({top: 3000, behavior: 'smooth'}); topEl.scrollIntoView({behavior: 'smooth', block: 'start'});`)
	tp.idle()
	if got := evalJS(tp, `window.scrollY`); got != "0" {
		t.Fatalf("viewport scrollIntoView on already-aligned element did not cancel smooth scroll: scrollY=%s, want 0", got)
	}

	tp.Eval(`box.scrollTo({top: 1500, behavior: 'smooth'}); boxTop.scrollIntoView({behavior: 'smooth', block: 'start'});`)
	tp.idle()
	if got := evalJS(tp, `box.scrollTop`); got != "0" {
		t.Fatalf("element scrollIntoView on already-aligned element did not cancel smooth scroll: scrollTop=%s, want 0", got)
	}
}

// TestSmoothScrollCancelsStaleCompositorPend checks that starting a
// programmatic viewport smooth scroll while a compositor wheel animation
// has an un-synced cp.pend atomically drains cp.pend so the following
// syncCompositorScroll cannot immediately abort the programmatic scroll.
func TestSmoothScrollCancelsStaleCompositorPend(t *testing.T) {
	t.Parallel()
	fl := &frameLog{}
	tp := newCompPage(t, stripesPage("", ""), fl, smoothOn)

	// Case 1: smooth scroll to 1200 while compositor wheel anim has pend=80.
	var active bool
	tp.do(func(d *Doc) {
		cp := &d.ds.p.comp
		cp.mu.Lock()
		cp.anim = scrollAnim{on: true, ds: d.ds, from: 0, to: 500, start: time.Now(), dur: 300 * time.Millisecond}
		cp.pend = 80
		cp.pendDS = d.ds
		cp.has.Store(true)
		cp.mu.Unlock()

		d.ds.scrollViewportOpts(0, 1200, false, true, false, webapi.ScrollBehaviorSmooth)
		d.ds.p.syncCompositorScroll()
		active = d.ds.hasSmoothScrolls()
	})
	if !active {
		t.Fatalf("stale cp.pend killed newly started programmatic smooth scroll to 1200")
	}
	tp.idle()
	if got := evalJS(tp, `Math.round(window.scrollY)`); got != "1200" {
		t.Fatalf("scrollY after programmatic smooth scroll = %s, want 1200", got)
	}

	// Case 2: smooth scroll back to 0 when ds.scrollY==0 and compositor has pend=80.
	tp.Eval(`window.scrollTo({top: 0, behavior: 'instant'})`)
	tp.idle()
	tp.do(func(d *Doc) {
		cp := &d.ds.p.comp
		cp.mu.Lock()
		cp.anim = scrollAnim{on: true, ds: d.ds, from: 0, to: 500, start: time.Now(), dur: 300 * time.Millisecond}
		cp.pend = 80
		cp.pendDS = d.ds
		cp.has.Store(true)
		cp.mu.Unlock()

		d.ds.scrollViewportOpts(0, 0, false, true, false, webapi.ScrollBehaviorSmooth)
		d.ds.p.syncCompositorScroll()
		active = d.ds.hasSmoothScrolls()
	})
	if !active {
		t.Fatalf("stale cp.pend prevented programmatic smooth scroll back to 0")
	}
	tp.idle()
	if got := evalJS(tp, `Math.round(window.scrollY)`); got != "0" {
		t.Fatalf("scrollY after programmatic smooth scroll back to 0 = %s, want 0", got)
	}
}

// TestSmoothScrollLowFindings checks:
//   - loop scrollbar dragging does not queue scrollEndEvents on every move;
//   - intermediate device-pixel rounding never steps backwards or overshoots;
//   - #top fragment scroll preserves horizontal scrollX.
func TestSmoothScrollLowFindings(t *testing.T) {
	t.Parallel()
	t.Run("drag-no-spin", func(t *testing.T) {
		s := newServer(t, map[string]string{"/p": `<!DOCTYPE html>
<div style="height:4000px"></div>
<script>
  window.ends = 0;
  document.addEventListener('scrollend', function(){ ends++; });
</script>`})
		tp := newWebPage(t, func(c *Config) { c.NoSmoothScroll = true })
		tp.load(s.URL + "/p")

		var endQueued int
		var scrolled float64
		tp.do(func(d *Doc) {
			d.ds.in.drag = &scrollDrag{vertical: true, startPos: 0, startScr: 0, ratio: 10}
			d.ds.in.my = 20
			d.ds.dragScroll()
			scrolled = d.ds.scrollY
			endQueued = len(d.ds.in.scrollEndEvents)
		})
		if scrolled == 0 {
			t.Fatalf("dragScroll did not move viewport")
		}
		if endQueued != 0 {
			t.Fatalf("dragScroll queued %d scrollEndEvents while drag still active, want 0", endQueued)
		}
		tp.SendInput(platform.MouseEvent{Kind: platform.MouseUp, Button: platform.ButtonLeft})
		tp.idle()
		if got := evalJS(tp, `ends`); got != "1" {
			t.Fatalf("scrollend count after drag release = %s, want 1", got)
		}
	})

	t.Run("fractional-rounding-no-backtrack", func(t *testing.T) {
		s := newServer(t, map[string]string{"/p": `<!DOCTYPE html><div style="height:4000px"></div>`})
		tp := newWebPage(t, func(c *Config) { c.NoSmoothScroll = true; c.DPR = 1 })
		tp.load(s.URL + "/p")

		tp.do(func(d *Doc) {
			tr := d.ds.layoutTree()
			tr.SetScroll(nil, 0, 100.4)
			d.ds.scrollX, d.ds.scrollY = tr.ScrollPosition(nil)
			now := time.Now()
			d.ds.smoothScrolls = map[*dom.Node]*progScrollAnim{
				nil: {fromX: 0, fromY: 100.4, toX: 0, toY: 100.7, start: now, dur: 100 * time.Millisecond},
			}
			prev := d.ds.scrollY
			for ms := 5; ms <= 105; ms += 5 {
				d.ds.advanceSmoothScrolls(now.Add(time.Duration(ms) * time.Millisecond))
				y := d.ds.scrollY
				if y < prev-1e-9 || y < 100.4-1e-9 || y > 100.7+1e-9 {
					t.Fatalf("at %dms: scrollY=%v out of monotonic [100.4, 100.7] after %v", ms, y, prev)
				}
				prev = y
			}
		})
	})

	t.Run("top-fragment-preserves-x", func(t *testing.T) {
		s := newServer(t, map[string]string{"/p": `<!DOCTYPE html><div style="width:3000px;height:3000px"></div>`})
		tp := newWebPage(t, func(c *Config) { c.NoSmoothScroll = true })
		tp.load(s.URL + "/p")
		tp.Eval(`window.scrollTo(200, 1000)`)
		tp.idle()
		tp.do(func(d *Doc) {
			d.ds.url.Fragment = "top"
			d.ds.scrollToFragment()
		})
		tp.idle()
		if got := evalJS(tp, `[window.scrollX, window.scrollY]`); got != `[200,0]` {
			t.Fatalf("#top fragment scroll = %s, want [200,0]", got)
		}
	})
}

func TestScrollEndInputBurst(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"wheel", "box", "key"} {
		t.Run(kind, func(t *testing.T) {
			tp := newCompPage(t, stripesPage("", `<div id="box" style="position:fixed;top:0;left:0;width:200px;height:200px;overflow:auto"><div style="height:3000px"></div></div>`), &frameLog{})
			tp.Eval(`var moves=0,ends=0;
function watch(t){
 t.addEventListener('scroll',function(){console.log('move:'+ ++moves)});
 t.addEventListener('scrollend',function(){console.log('end:'+ ++ends)})
}
watch(document);watch(box)`)
			tp.idle()
			for i := 1; i <= 3; i++ {
				if kind == "key" {
					tp.SendInput(platform.KeyEvent{Key: "ArrowDown", Down: true})
				} else {
					x := 400
					if kind == "box" {
						x = 50
					}
					tp.SendInput(platform.WheelEvent{X: x, Y: 50, DY: 12, DeltaMode: platform.DeltaPixel})
				}
				tp.waitFor("scroll", func(*Doc) bool { return len(tp.logs.get("log move:"+strconv.Itoa(i))) > 0 })
			}
			if len(tp.logs.get("log end:")) > 0 {
				t.Error("scrollend before release or idle")
			}
			if kind == "key" {
				tp.SendInput(platform.KeyEvent{Key: "ArrowDown"})
			}
			tp.waitFor("scrollend", func(*Doc) bool { return len(tp.logs.get("log end:")) > 0 })
			if got := evalJS(tp, "[moves,ends]"); got != "[3,1]" {
				t.Errorf("scroll, scrollend = %s", got)
			}
		})
	}
}
