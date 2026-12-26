package ui

import (
	"strings"
	"testing"
	"time"

	"browser/engine"
	"browser/platform"
	"browser/profile"
)

// sendHandleClick feeds a move+down+up directly into Browser.handle on the UI
// goroutine without yielding to render(), reproducing events that drain before
// the next frame paints on a loaded machine.
func sendHandleClick(b *Browser, x, y int) {
	b.handle(platform.MouseEvent{X: x, Y: y, Kind: platform.MouseMove})
	b.handle(platform.MouseEvent{X: x, Y: y, Kind: platform.MouseDown, Button: platform.ButtonLeft, Buttons: 1})
	b.handle(platform.MouseEvent{X: x, Y: y, Kind: platform.MouseUp, Button: platform.ButtonLeft})
}

func TestGPUBarResizeBeforeRenderBlocksNeverClick(t *testing.T) {
	if _, forced := engine.GPUEnvOverride(); forced {
		t.Skip("BROWSER_GPU is set")
	}
	cases := []struct {
		name  string
		w1    int
		delta int // if non-zero, target width is w1 + delta; else computed to overlap
	}{
		{name: "cross_narrow", w1: 550, delta: 15}, // 550 -> 565 crosses jsBarNarrow (560)
		{name: "narrow", w1: 900, delta: -140},     // 900 -> 760 shifts "Don't ask again" over old "Allow"
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := gpuBarServer(t)
			prof := guiProfile()
			win := newFancy(tc.w1, 600, 1)
			b, done := startMenuUI(t, Config{Window: win, Home: srv.URL + "/", Profile: prof, Scripting: true, Quiet: true})
			defer quitUI(t, win, done)

			waitUntil(t, "page", func() bool { return strings.HasPrefix(win.Title(), "gl") })
			onUI(t, b, func() { b.jsHintDone() })
			_ = engine.SetGPUMode(prof.Prefs(), engine.GPUModeAsk)
			onUI(t, b, func() { b.gpuGotHint(b.cur(), engine.GPUHint{Site: "127.0.0.1"}) })
			waitUntil(t, "gpu bar ready", func() (ok bool) {
				onUI(t, b, func() { ok = !b.gpuBarEarly() })
				return
			})

			w2 := tc.w1 + tc.delta
			var allowX, allowY int
			var earlyAfterClick bool
			onUI(t, b, func() {
				r1, ok := b.gpuBarRect()
				if !ok {
					t.Fatal("gpu bar not shown")
				}
				_, allow1, _, _ := b.gpuBarParts(b.painter(nil), r1)
				allowX, allowY = centerOf(allow1, b.scale)

				// Resize and deliver the queued click before render() can paint.
				_ = win.Resize(w2, 600)
				b.handle(platform.ResizeEvent{W: w2, H: 600})

				r2, ok := b.gpuBarRect()
				if !ok {
					t.Fatal("gpu bar vanished on resize")
				}
				_, _, never2, _ := b.gpuBarParts(b.painter(nil), r2)
				pt := b.devPt(allowX, allowY)
				if !never2.Contains(pt) {
					t.Fatalf("test setup error: new never rect %+v does not contain old allow center %+v", never2, pt)
				}

				sendHandleClick(b, allowX, allowY)
				earlyAfterClick = b.gpuBarEarly()
			})

			ps := prof.PermissionPrefs()
			if got := engine.GPUPermission(ps, "127.0.0.1"); got != profile.ToggleDefault {
				t.Fatalf("click aimed at Allow after unpainted resize stored %v (want ToggleDefault)", got)
			}
			if !earlyAfterClick {
				t.Fatal("gpuBarEarly() was false for moved/unpainted bar")
			}

			// Wait for the next render to paint the resized bar and verify permInputDelay restarted.
			waitUntil(t, "resized bar painted", func() (ok bool) {
				onUI(t, b, func() {
					r, shown := b.gpuBarRect()
					ok = shown && int(r.W()) == w2 && !b.gpubar.shown.IsZero()
				})
				return
			})
			var earlyAfterPaint bool
			onUI(t, b, func() {
				earlyAfterPaint = b.gpuBarEarly()
				// Immediate click on new "never" right after repaint must still be refused.
				r, _ := b.gpuBarRect()
				_, _, never2, _ := b.gpuBarParts(b.painter(nil), r)
				nx, ny := centerOf(never2, b.scale)
				sendHandleClick(b, nx, ny)
			})
			if !earlyAfterPaint {
				t.Fatal("permInputDelay did not restart after resize repaint")
			}
			if got := engine.GPUPermission(ps, "127.0.0.1"); got != profile.ToggleDefault {
				t.Fatalf("early click after resize repaint stored %v", got)
			}

			// Once the fresh input delay elapses, clicking the new Allow works.
			gpuBarClick(t, b, win, "allow")
			waitUntil(t, "allow stored", func() bool {
				return engine.GPUPermission(ps, "127.0.0.1") == profile.ToggleAllow
			})
		})
	}
}

func TestGPUBarReloadClearingToGPUBlocksNeverClick(t *testing.T) {
	if _, forced := engine.GPUEnvOverride(); forced {
		t.Skip("BROWSER_GPU is set")
	}
	srv := gpuBarServer(t)
	prof := guiProfile()
	win := newFancy(900, 600, 1)
	b, done := startMenuUI(t, Config{Window: win, Home: srv.URL + "/", Profile: prof, Scripting: true, Quiet: true})
	defer quitUI(t, win, done)

	waitUntil(t, "page", func() bool { return strings.HasPrefix(win.Title(), "gl") })
	onUI(t, b, func() { b.jsHintDone() })
	_ = engine.SetGPUMode(prof.Prefs(), engine.GPUModeAsk)

	// Queue both barGPU and barReload; barReload has higher priority and shows first.
	onUI(t, b, func() {
		b.gpuGotHint(b.cur(), engine.GPUHint{Site: "127.0.0.1"})
		b.reloadGotNotice(b.cur(), engine.ReloadNotice{Reason: engine.ReloadReasonGPU, Site: "127.0.0.1", Needed: true})
	})
	waitUntil(t, "reload bar ready", func() (ok bool) {
		onUI(t, b, func() {
			req, shown := b.gpuBarCur()
			ok = shown && req.kind == barReload && !b.gpuBarEarly()
		})
		return
	})

	var earlyAfterClear bool
	onUI(t, b, func() {
		r1, ok := b.gpuBarRect()
		if !ok {
			t.Fatal("reload bar not shown")
		}
		_, reloadBtn, _, _ := b.gpuBarParts(b.painter(nil), r1)
		rx, ry := centerOf(reloadBtn, b.scale)

		// Clear barReload before render(), exposing barGPU whose "Don't ask again"
		// occupies the exact same flush-right slot as "Reload".
		b.reloadGotNotice(b.cur(), engine.ReloadNotice{Reason: engine.ReloadReasonGPU, Needed: false})
		req, ok := b.gpuBarCur()
		if !ok || req.kind != barGPU {
			t.Fatalf("expected barGPU behind barReload, got %+v %v", req, ok)
		}
		r2, _ := b.gpuBarRect()
		_, _, never2, _ := b.gpuBarParts(b.painter(nil), r2)
		if !never2.Contains(b.devPt(rx, ry)) {
			t.Fatalf("test setup error: barGPU never rect %+v does not contain reload center %+v", never2, b.devPt(rx, ry))
		}

		sendHandleClick(b, rx, ry)
		earlyAfterClear = b.gpuBarEarly()
	})

	ps := prof.PermissionPrefs()
	if got := engine.GPUPermission(ps, "127.0.0.1"); got != profile.ToggleDefault {
		t.Fatalf("click aimed at Reload stored %v on exposed barGPU (want ToggleDefault)", got)
	}
	if !earlyAfterClear {
		t.Fatal("gpuBarEarly() was false after barReload cleared to expose barGPU")
	}
	if s := gpuBarShownNow(t, b); s != "127.0.0.1" {
		t.Fatalf("expected barGPU still shown, got %q", s)
	}
}

func TestGPUBarHideAsSoleOverlayRestartsDelay(t *testing.T) {
	if _, forced := engine.GPUEnvOverride(); forced {
		t.Skip("BROWSER_GPU is set")
	}
	srv := gpuBarServer(t)
	prof := guiProfile()
	win := newFancy(900, 600, 1)
	b, done := startMenuUI(t, Config{Window: win, Home: srv.URL + "/", Profile: prof, Scripting: true, Quiet: true})
	defer quitUI(t, win, done)

	waitUntil(t, "page", func() bool { return strings.HasPrefix(win.Title(), "gl") })
	onUI(t, b, func() { b.jsHintDone() })
	_ = engine.SetGPUMode(prof.Prefs(), engine.GPUModeAsk)

	onUI(t, b, func() { b.gpuGotHint(b.cur(), engine.GPUHint{Site: "127.0.0.1"}) })
	waitUntil(t, "gpu bar ready", func() (ok bool) {
		onUI(t, b, func() { ok = !b.gpuBarEarly() })
		return
	})
	onUI(t, b, func() {
		if n := len(b.overlayRects()); n != 1 {
			t.Fatalf("expected barGPU to be the sole overlay, got %d overlays", n)
		}
	})

	// Hide barGPU so paintBrowse hits the len(rs) == 0 path.
	gpuBarClick(t, b, win, "close")
	waitUntil(t, "sole overlay hidden and rendered", func() (ok bool) {
		onUI(t, b, func() { ok = len(b.overlayRects()) == 0 && len(b.fx.shown) == 0 })
		return
	})

	// Re-show barGPU on the SAME tab, SAME site, SAME window size.
	var earlyBeforePaint bool
	onUI(t, b, func() {
		b.gpuGotHint(b.cur(), engine.GPUHint{Site: "127.0.0.1"})
		earlyBeforePaint = b.gpuBarEarly()
		// An immediate click before paint must be refused.
		r, _ := b.gpuBarRect()
		_, _, neverR, _ := b.gpuBarParts(b.painter(nil), r)
		nx, ny := centerOf(neverR, b.scale)
		sendHandleClick(b, nx, ny)
	})
	ps := prof.PermissionPrefs()
	if !earlyBeforePaint {
		t.Fatal("gpuBarEarly() was false before paint when barGPU reappeared after len(rs)==0 hide")
	}
	if got := engine.GPUPermission(ps, "127.0.0.1"); got != profile.ToggleDefault {
		t.Fatalf("unpainted reappearance accepted click and stored %v", got)
	}

	// Wait for repaint, then confirm a fresh permInputDelay is enforced after paint too.
	waitUntil(t, "reappeared bar painted", func() (ok bool) {
		onUI(t, b, func() { ok = !b.gpubar.shown.IsZero() && len(b.fx.shown) == 1 })
		return
	})
	var earlyAfterPaint bool
	onUI(t, b, func() {
		earlyAfterPaint = b.gpuBarEarly()
		r, _ := b.gpuBarRect()
		_, _, neverR, _ := b.gpuBarParts(b.painter(nil), r)
		nx, ny := centerOf(neverR, b.scale)
		sendHandleClick(b, nx, ny)
	})
	if !earlyAfterPaint {
		t.Fatal("gpuBarEarly() was false right after reappearance paint (0 ms permInputDelay)")
	}
	if got := engine.GPUPermission(ps, "127.0.0.1"); got != profile.ToggleDefault {
		t.Fatalf("early click right after reappearance paint stored %v", got)
	}
}

func TestHWVideoAndReloadBarChangeRestartsDelay(t *testing.T) {
	if _, forced := engine.HWVideoEnvOverride(); forced {
		t.Skip("BROWSER_HWCODEC is set")
	}
	srv := gpuBarServer(t)
	prof := guiProfile()
	win := newFancy(900, 600, 1)
	b, done := startMenuUI(t, Config{Window: win, Home: srv.URL + "/", Profile: prof, Scripting: true, Quiet: true})
	defer quitUI(t, win, done)

	waitUntil(t, "page", func() bool { return strings.HasPrefix(win.Title(), "gl") })
	onUI(t, b, func() { b.jsHintDone() })
	_ = engine.SetHWVideoMode(prof.Prefs(), engine.HWVideoSites)
	ps := prof.PermissionPrefs()

	// 1. barHWVideo site change on the same tab/box restarts permInputDelay.
	onUI(t, b, func() {
		b.hwvGotPrompt(b.cur(), engine.HWVideoPrompt{Site: "video-a.example", TopSite: "127.0.0.1"})
	})
	waitUntil(t, "hwv site A ready", func() (ok bool) {
		onUI(t, b, func() { ok = !b.gpuBarEarly() })
		return
	})

	var earlyBeforePaint bool
	onUI(t, b, func() {
		b.hwvGotPrompt(b.cur(), engine.HWVideoPrompt{Site: "video-b.example", TopSite: "127.0.0.1"})
		earlyBeforePaint = b.gpuBarEarly()
		r, _ := b.gpuBarRect()
		_, allowR, _, _ := b.gpuBarParts(b.painter(nil), r)
		ax, ay := centerOf(allowR, b.scale)
		sendHandleClick(b, ax, ay)
	})
	if !earlyBeforePaint {
		t.Fatal("barHWVideo site change did not mark bar early before paint")
	}
	if got := engine.HWVideoPermission(ps, "video-b.example"); got != profile.ToggleDefault {
		t.Fatalf("click before repaint on replaced barHWVideo stored %v", got)
	}
	// Let render() paint site B and verify fresh permInputDelay is active.
	time.Sleep(30 * time.Millisecond)
	var earlyAfterPaint bool
	onUI(t, b, func() {
		earlyAfterPaint = b.gpuBarEarly()
	})
	if !earlyAfterPaint {
		t.Fatal("barHWVideo site change on same box/tab/kind did not restart permInputDelay")
	}

	// 2. barHWVideo unpainted resize cannot turn an Allow click into Block.
	waitUntil(t, "hwv site B ready", func() (ok bool) {
		onUI(t, b, func() { ok = !b.gpuBarEarly() })
		return
	})
	onUI(t, b, func() {
		r1, _ := b.gpuBarRect()
		_, allow1, _, _ := b.gpuBarParts(b.painter(nil), r1)
		ax, ay := centerOf(allow1, b.scale)
		_ = win.Resize(760, 600)
		b.handle(platform.ResizeEvent{W: 760, H: 600})
		r2, _ := b.gpuBarRect()
		_, _, never2, _ := b.gpuBarParts(b.painter(nil), r2)
		if !never2.Contains(b.devPt(ax, ay)) {
			t.Fatalf("test setup error: hwv never rect %+v does not contain old allow center %+v", never2, b.devPt(ax, ay))
		}
		sendHandleClick(b, ax, ay)
	})
	if got := engine.HWVideoPermission(ps, "video-b.example"); got != profile.ToggleDefault {
		t.Fatalf("barHWVideo unpainted resize turned Allow click into %v", got)
	}

	// 3. barReload reason change (gpu -> js) on the same tab/box restarts permInputDelay.
	onUI(t, b, func() {
		b.reloadGotNotice(b.cur(), engine.ReloadNotice{Reason: engine.ReloadReasonGPU, Site: "127.0.0.1", Needed: true})
	})
	waitUntil(t, "reload bar gpu ready", func() (ok bool) {
		onUI(t, b, func() {
			req, shown := b.gpuBarCur()
			ok = shown && req.kind == barReload && req.reason == engine.ReloadReasonGPU && !b.gpuBarEarly()
		})
		return
	})
	onUI(t, b, func() {
		b.reloadGotNotice(b.cur(), engine.ReloadNotice{Reason: engine.ReloadReasonGPU, Needed: false})
		b.reloadGotNotice(b.cur(), engine.ReloadNotice{Reason: engine.ReloadReasonJS, Site: "127.0.0.1", Needed: true})
	})
	time.Sleep(30 * time.Millisecond)
	var reloadEarly bool
	onUI(t, b, func() {
		req, shown := b.gpuBarCur()
		if !shown || req.kind != barReload || req.reason != engine.ReloadReasonJS {
			t.Fatalf("expected barReload js, got %+v %v", req, shown)
		}
		reloadEarly = b.gpuBarEarly()
	})
	if !reloadEarly {
		t.Fatal("barReload reason change did not restart permInputDelay")
	}
}

func TestJSBarSafeHitTestingAndHideRestartsDelay(t *testing.T) {
	srv := jsBarServer(t)
	prof := guiProfile()
	win := newFancy(600, 600, 1)
	b, done := startMenuUI(t, Config{Window: win, Home: srv.URL + "/", Profile: prof, Scripting: true, Quiet: true})
	defer quitUI(t, win, done)

	waitUntil(t, "shell page", func() bool { return strings.HasPrefix(win.Title(), "shell") })
	onUI(t, b, func() { b.jsHintDone() })
	waitUntil(t, "js bar ready", func() (ok bool) {
		onUI(t, b, func() { ok = b.jsBarShown() && !b.jsBarEarly() })
		return
	})

	// 1. Widen 600 -> 720 before render() so unpainted "Allow for this site" (always)
	// shifts right onto the painted "Just this time" (once) center.
	var earlyBeforePaint bool
	onUI(t, b, func() {
		r1, ok := b.jsBarRect()
		if !ok {
			t.Fatal("js bar not shown")
		}
		_, _, once1, _ := b.jsBarParts(b.painter(nil), r1)
		ox, oy := centerOf(once1, b.scale)

		_ = win.Resize(720, 600)
		b.handle(platform.ResizeEvent{W: 720, H: 600})

		r2, ok := b.jsBarRect()
		if !ok {
			t.Fatal("js bar vanished on resize")
		}
		_, always2, _, _ := b.jsBarParts(b.painter(nil), r2)
		if !always2.Contains(b.devPt(ox, oy)) {
			t.Fatalf("test setup error: new always rect %+v does not contain old once center %+v", always2, b.devPt(ox, oy))
		}

		sendHandleClick(b, ox, oy)
		earlyBeforePaint = b.jsBarEarly()
	})
	if !earlyBeforePaint {
		t.Fatal("jsBarEarly() was false for moved/unpainted bar")
	}
	if ss, ok := prof.Prefs().Site("127.0.0.1"); ok && ss.JavaScript != profile.ToggleDefault {
		t.Fatalf("unpainted jsBar resize turned Once click into permanent site allow: %+v", ss)
	}
	if v := jsState(t, b); v.tier != profile.JSBlocked {
		t.Fatalf("unpainted jsBar resize click changed tier: %+v", v)
	}

	// Wait for the resized jsBar to paint and finish its fresh permInputDelay.
	waitUntil(t, "resized js bar ready", func() (ok bool) {
		onUI(t, b, func() {
			r, shown := b.jsBarRect()
			ok = shown && int(r.W()) == 720 && !b.jsBarEarly()
		})
		return
	})

	// 2. Hide jsBar as sole overlay (paintBrowse len(rs) == 0), then unhide on the
	// same tab/doc/size and verify a fresh permInputDelay is enforced.
	onUI(t, b, func() {
		if n := len(b.overlayRects()); n != 1 {
			t.Fatalf("expected jsBar to be the sole overlay, got %d overlays", n)
		}
		if b.jsbar.hidden == nil {
			b.jsbar.hidden = map[*tab]string{}
		}
		b.jsbar.hidden[b.cur()] = jsBarDoc(b.cur().url)
		b.fxDirty()
	})
	waitUntil(t, "js bar hidden and rendered", func() (ok bool) {
		onUI(t, b, func() { ok = len(b.overlayRects()) == 0 && len(b.fx.shown) == 0 })
		return
	})

	var earlyOnUnhide bool
	onUI(t, b, func() {
		delete(b.jsbar.hidden, b.cur())
		b.fxDirty()
		earlyOnUnhide = b.jsBarEarly()
		r, _ := b.jsBarRect()
		_, alwaysR, _, _ := b.jsBarParts(b.painter(nil), r)
		ax, ay := centerOf(alwaysR, b.scale)
		sendHandleClick(b, ax, ay)
	})
	if !earlyOnUnhide {
		t.Fatal("jsBarEarly() was false before paint when jsBar reappeared after len(rs)==0 hide")
	}
	if ss, ok := prof.Prefs().Site("127.0.0.1"); ok && ss.JavaScript != profile.ToggleDefault {
		t.Fatalf("unpainted jsBar reappearance accepted click: %+v", ss)
	}

	waitUntil(t, "reappeared js bar painted", func() (ok bool) {
		onUI(t, b, func() { ok = !b.jsbar.shown.IsZero() && len(b.fx.shown) == 1 })
		return
	})
	var earlyAfterPaint bool
	onUI(t, b, func() {
		earlyAfterPaint = b.jsBarEarly()
		r, _ := b.jsBarRect()
		_, alwaysR, _, _ := b.jsBarParts(b.painter(nil), r)
		ax, ay := centerOf(alwaysR, b.scale)
		sendHandleClick(b, ax, ay)
	})
	if !earlyAfterPaint {
		t.Fatal("jsBarEarly() was false right after reappearance paint (0 ms permInputDelay)")
	}
	if ss, ok := prof.Prefs().Site("127.0.0.1"); ok && ss.JavaScript != profile.ToggleDefault {
		t.Fatalf("early click right after jsBar reappearance paint stored: %+v", ss)
	}
}
