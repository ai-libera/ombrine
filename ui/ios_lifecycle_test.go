package ui

import (
	"image"
	"path/filepath"
	"runtime"
	"testing"

	"browser/internal/iosenv"
	"browser/platform"
)

func TestIOSMobileHooksAndLifecycle(t *testing.T) {
	defer iosenv.SetActiveForTest(true)()
	if !mobileRestore() {
		t.Error("mobileRestore() = false on iOS")
	}
	if !singleWindowPlatform() {
		t.Error("singleWindowPlatform() = false on iOS")
	}
	srv := tabServer(t)
	h := startTabs(t, Config{Home: srv.URL + "/p/1"}, false)
	h.waitFor("p1", func() bool { return !h.b.cur().loading })
	h.on(func() {
		if !h.b.mobileViewport() {
			t.Error("mobileViewport() = false on iOS")
		}
		h.b.handleLifecycle(platform.LifecycleEvent{State: platform.LifecyclePaused})
		h.b.handleLifecycle(platform.LifecycleEvent{State: platform.LifecycleStopped})
		if !h.b.vlStopped {
			t.Error("vlStopped = false after LifecycleStopped")
		}
		h.b.handleLifecycle(platform.LifecycleEvent{State: platform.LifecycleStarted})
		if h.b.vlStopped {
			t.Error("vlStopped = true after LifecycleStarted")
		}
	})
}

func TestIOSCloseLastTab(t *testing.T) {
	defer iosenv.SetActiveForTest(true)()
	h := startTabs(t, Config{Home: "about:blank"}, false)
	defer h.stop()
	h.on(func() {
		b := h.b
		mods := platform.Mods(platform.ModCtrl)
		if runtime.GOOS == "darwin" {
			mods = platform.ModMeta
		}
		for range 2 {
			old := b.cur()
			b.addrFocus, b.addr = true, []rune("unfinished")
			b.handleKey(platform.KeyEvent{Key: "w", Mods: mods, Down: true})
			if b.addrFocus || len(b.addr) != 0 {
				t.Error("closed tab left an address edit behind")
			}
			if b.quit || len(b.tabs) != 1 || b.cur() == nil || b.cur() == old {
				t.Errorf("close left quit=%v, tabs=%d, replaced=%v", b.quit, len(b.tabs), b.cur() != old)
				return
			}
		}
	})
}

func TestIOSPrintDownloadDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("iOS requires POSIX container paths")
	}
	defer iosenv.SetActiveForTest(true)()
	data := t.TempDir()
	iosenv.Configure(data, "", "", 0, 0)
	if got, want := new(Browser).downloadDir(), filepath.Join(data, "Downloads"); got != want {
		t.Errorf("PDF directory = %q, want %q", got, want)
	}
}

// The iOS URL keyboard has no space key, so the address bar asks for the
// search layout there; the action key stays Go.
func TestIOSAddressBarKeyboard(t *testing.T) {
	for _, ios := range []bool{false, true} {
		restore := iosenv.SetActiveForTest(ios)
		win := &kbdWindow{}
		b := &Browser{textInput: win}
		if !b.addrTextInputState(image.Rect(0, 0, 1, 10)) {
			t.Fatal("no state sent")
		}
		restore()
		win.kmu.Lock()
		st := win.states[len(win.states)-1]
		win.kmu.Unlock()
		want := platform.TextInputURL
		if ios {
			want = platform.TextInputSearch
		}
		if st.Kind != want || st.Action != platform.ActionGo {
			t.Errorf("ios %v: kind %v action %v, want kind %v and Go", ios, st.Kind, st.Action, want)
		}
	}
}
