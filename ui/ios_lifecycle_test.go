package ui

import (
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
