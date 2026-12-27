package engine

import (
	"testing"

	"browser/platform"
)

func TestInspectResponsive(t *testing.T) {
	t.Parallel()
	target := loadPage(t, `<title>Demo</title>`)
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=responsive&op=responsive&cmd=phone")
	waitText(t, tp, "controls", "Choose 160")
	if w, _, _ := target.ResponsivePreview(); w != 0 {
		t.Fatal("URL activated preview")
	}
	act := func(cmd string) { ipAct(tp, formWith("cmd", cmd), nil, "cmd="+cmd) }
	act("phone")
	waitText(t, tp, "phone", "390 × 844 CSS px")
	if got := evalJS(target, `[innerWidth,innerHeight,matchMedia('(width:390px)').matches]`); got != "[390,844,true]" {
		t.Fatalf("phone: %s", got)
	}
	target.SendInput(platform.ResizeEvent{W: 612, H: 311})
	target.idle()
	if w, h, _ := target.ResponsivePreview(); w < 1 || w > 612 || h != 311 {
		t.Fatalf("preview: %dx%d", w, h)
	}
	act("rotate")
	waitText(t, tp, "landscape", "844 × 390 CSS px")
	act("touch")
	waitText(t, tp, "touch", "Use mouse")
	if got := evalJS(target, `[innerWidth,innerHeight,navigator.maxTouchPoints,matchMedia('(pointer:coarse)').matches]`); got != "[844,390,1,true]" {
		t.Fatalf("touch: %s", got)
	}
	ipAct(tp, formWith("cmd", "apply"), map[string]string{"width": "480", "height": "640"}, "cmd=apply")
	waitText(t, tp, "custom", "480 × 640 CSS px")
	act("restore")
	waitText(t, tp, "restored", "612 × 311 CSS px")
	if got := evalJS(target, `[innerWidth,innerHeight,navigator.maxTouchPoints]`); got != "[612,311,0]" {
		t.Fatalf("restore: %s", got)
	}
	act("tablet")
	waitText(t, tp, "tablet", "768 × 1024 CSS px")
	tp.load("about:blank")
	target.waitFor("inspector gone", func(d *Doc) bool { return d.ds.p.responsive.owner == nil })
}

func TestInspectResponsiveNavigation(t *testing.T) {
	t.Parallel()
	target := loadPage(t, "<title>Original</title>")
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=responsive")
	waitText(t, tp, "controls", "Choose 160")
	ipAct(tp, formWith("cmd", "laptop"), nil, "cmd=laptop")
	waitText(t, tp, "laptop", "1366 × 768 CSS px")
	target.load("about:blank")
	if w, _, _ := target.ResponsivePreview(); w != 0 {
		t.Fatal("preview leaked into next document")
	}
}

func TestInspectResponsiveTouchBindings(t *testing.T) {
	t.Parallel()
	target := loadPage(t, `<title>Touch bindings</title>`)
	panel := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=responsive")
	waitText(t, panel, "responsive controls", "Choose 160")
	assertJS := func(src, want string) {
		t.Helper()
		if got := evalJS(target, src); got != want {
			t.Errorf("%s = %s, want %s", src, got, want)
		}
	}
	const touchSurface = `[navigator.maxTouchPoints,'ontouchstart' in window,'ontouchstart' in document,'ontouchstart' in document.body]`
	assertJS(touchSurface, "[0,false,false,false]")
	target.Eval(`Object.defineProperty(Document.prototype, 'ontouchcancel', {value: 41, configurable: true})`)
	ipAct(panel, formWith("cmd", "phone"), nil, "cmd=phone")
	waitText(t, panel, "phone viewport", "390 × 844 CSS px")
	ipAct(panel, formWith("cmd", "touch"), nil, "cmd=touch")
	waitText(t, panel, "touch on", "Use mouse")
	assertJS(touchSurface, "[1,true,true,true]")
	assertJS(`document.ontouchcancel`, "41")
	assertJS(`(() => {
		let seen = 0;
		window.ontouchstart = () => seen++;
		document.body.dispatchEvent(new TouchEvent('touchstart', {bubbles:true}));
		Object.defineProperty(window, 'ontouchend', {value: 42, configurable: true});
		return seen;
	})()`, "1")
	ipAct(panel, formWith("cmd", "restore"), nil, "cmd=restore")
	target.waitFor("preview restored", func(d *Doc) bool { return d.ds.p.responsive.owner == nil })
	assertJS(touchSurface, "[0,false,false,false]")
	assertJS(`[document.ontouchcancel, window.ontouchend]`, "[41,42]")
}

func TestInspectResponsiveKeepsNativeTouch(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<script>window.ontouchstart = function nativeHandler() {}</script>`, func(c *Config) {
		c.MaxTouchPoints = 5
	})
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=responsive")
	waitText(t, tp, "responsive controls", "Choose 160")
	ipAct(tp, formWith("cmd", "phone"), nil, "cmd=phone")
	waitText(t, tp, "phone viewport", "390 × 844 CSS px")
	ipAct(tp, formWith("cmd", "touch"), nil, "cmd=touch")
	waitText(t, tp, "simulated touch", "Use mouse")
	const surface = `[navigator.maxTouchPoints, window.ontouchstart.name, 'ontouchstart' in document]`
	wantJS(t, target, surface, `[5,"nativeHandler",true]`)
	ipAct(tp, formWith("cmd", "restore"), nil, "cmd=restore")
	target.waitFor("preview restored", func(d *Doc) bool { return d.ds.p.responsive.owner == nil })
	wantJS(t, target, surface, `[5,"nativeHandler",true]`)
}
