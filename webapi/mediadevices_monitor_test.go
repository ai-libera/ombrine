package webapi_test

import "testing"

func TestDisplayMonitorValidation(t *testing.T) {
	e, h := newCaptureEnv(t, "")
	h.Activation = true
	for _, options := range []string{
		"{monitorTypeSurfaces:'other'}",
		"{monitorTypeSurfaces:'exclude',video:{displaySurface:'monitor'}}",
		"{monitorTypeSurfaces:'exclude',video:{displaySurface:['monitor','monitor']}}",
	} {
		got := await(t, e, "navigator.mediaDevices.getDisplayMedia("+options+").then(s => { s.getTracks().forEach(t => t.stop()); return 'accepted' }, e => e.name)")
		if got != "TypeError" {
			t.Errorf("%s: got %s, want TypeError", options, got)
		}
	}
	if h.consumed != 0 || len(h.display) != 0 {
		t.Error("invalid options reached the display picker")
	}
}

func TestDisplayMonitorEnumsBeforeActivation(t *testing.T) {
	e, h := newCaptureEnv(t, "")
	h.Activation = false
	for _, key := range []string{"monitorTypeSurfaces", "selfBrowserSurface", "surfaceSwitching", "systemAudio"} {
		got := await(t, e, "navigator.mediaDevices.getDisplayMedia({"+key+":'other'}).catch(e => e.name)")
		if got != "TypeError" {
			t.Errorf("%s: got %s, want TypeError", key, got)
		}
	}
}
