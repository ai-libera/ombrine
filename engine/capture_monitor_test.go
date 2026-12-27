package engine

import (
	"testing"

	"browser/platform"
	"browser/platform/headless"
)

func TestDisplayMonitorChoices(t *testing.T) {
	fakeCapture(t)
	srv := newServer(t, map[string]string{"/": "<title>Call</title>"})
	for _, tc := range []struct {
		options string
		want    string
	}{
		{"{}", "browser monitor window "},
		{"{monitorTypeSurfaces:'include'}", "browser monitor window "},
		{"{monitorTypeSurfaces:'exclude'}", "browser window "},
		{"{monitorTypeSurfaces:'exclude',video:{displaySurface:['monitor','window']}}", "browser window "},
		{"{monitorTypeSurfaces:'exclude',selfBrowserSurface:'exclude'}", "window "},
	} {
		t.Run(tc.options, func(t *testing.T) {
			cp := newCapPage(t, true, func(c *Config) { c.ScriptingEnabled = true })
			cp.load(srv.URL + "/")
			cp.do(func(d *Doc) { d.ds.notifyActivation() })
			cp.Eval("navigator.mediaDevices.getDisplayMedia(" + tc.options + ").catch(() => {})")
			req, decide := cp.pr.next(t, 0)
			decide(PermissionDecision{})
			var got string
			for _, choice := range req.Displays {
				got += choice.Kind + " "
			}
			if got != tc.want || req.SystemPicker {
				t.Errorf("choices %q, system picker %v, want %q", got, req.SystemPicker, tc.want)
			}
		})
	}
}

type pickerBackend struct{ platform.CaptureBackend }

func (b pickerBackend) ScreenCapture(w platform.Window) (platform.ScreenCapturer, error) {
	sc, err := b.CaptureBackend.ScreenCapture(w)
	return testWindowPicker{sc}, err
}

type testWindowPicker struct{ platform.ScreenCapturer }

func (testWindowPicker) SystemPicker() bool { return true }

func (s testWindowPicker) OpenWindow(fps float64, cursor bool) (platform.VideoCapture, error) {
	return s.ScreenCapturer.Open(headless.FakeWindowID, fps, cursor)
}

func (testWindowPicker) Open(string, float64, bool) (platform.VideoCapture, error) {
	// An unrestricted dialog could return a monitor.
	return nil, platform.ErrNoCapture
}

func TestDisplayMonitorSystemPicker(t *testing.T) {
	platform.SetCaptureBackend(pickerBackend{fakeCapture(t)})
	srv := newServer(t, map[string]string{"/": "<title>Call</title>"})
	for _, tc := range []struct {
		options string
		tabs    int
	}{
		{"{monitorTypeSurfaces:'exclude'}", 1},
		{"{monitorTypeSurfaces:'exclude',selfBrowserSurface:'exclude'}", 0},
	} {
		t.Run(tc.options, func(t *testing.T) {
			cp := newCapPage(t, true, func(c *Config) { c.ScriptingEnabled = true })
			cp.load(srv.URL + "/")
			cp.do(func(d *Doc) { d.ds.notifyActivation() })
			cp.Eval("navigator.mediaDevices.getDisplayMedia(" + tc.options + `).then(s => {
				const track = s.getVideoTracks()[0];
				document.title = String(track.getSettings().displaySurface);
				track.stop();
			}, e => document.title = e.name)`)
			var result string
			cp.waitFor("picker or rejection", func(d *Doc) bool {
				result = d.Document().Title()
				return cp.pr.count() > 0 || result != "Call"
			})
			if result != "Call" {
				t.Fatalf("expected picker, got %s", result)
			}
			req, decide := cp.pr.next(t, 0)
			if !req.SystemPicker || len(req.Displays) != tc.tabs {
				decide(PermissionDecision{})
				t.Fatalf("system picker %v, displays %d, want picker and %d tabs", req.SystemPicker, len(req.Displays), tc.tabs)
			}
			decide(PermissionDecision{Allow: true, DisplaySource: SystemPickerToken})
			cp.waitFor("window capture", func(d *Doc) bool {
				result = d.Document().Title()
				return result != "Call"
			})
			if result != "window" {
				t.Errorf("got %s, want window", result)
			}
		})
	}
}
