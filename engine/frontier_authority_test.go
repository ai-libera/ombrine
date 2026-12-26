package engine

import (
	"testing"
	"time"

	"browser/platform/headless"
	"browser/profile"
)

// AUTH-08: prompt authority belongs to a document identity, not its URL.
// A late approval for an earlier document must not approve a new pending
// request after reloading the identical URL, or persist a remembered grant.
func TestFrontierCaptureSameURLReplacement(t *testing.T) {
	set := fakeCapture(t)
	srv := newServer(t, map[string]string{"/": "<p>capture"})
	cp := newCapPage(t, true)
	cp.load(srv.URL + "/")
	oldResult := cp.gum(camReq)
	oldPrompt, oldDecide := cp.pr.next(t, 0)
	cp.load(srv.URL + "/")
	select {
	case <-oldPrompt.Cancel:
	case <-time.After(testTimeout):
		t.Fatal("same-URL replacement did not withdraw the old prompt")
	}
	newResult := cp.gum(camReq)
	newPrompt, newDecide := cp.pr.next(t, 1)
	oldDecide(PermissionDecision{Allow: true, Remember: true})
	cp.idle()
	select {
	case r := <-oldResult:
		t.Fatalf("old document received a result: %+v", r)
	default:
	}
	select {
	case r := <-newResult:
		t.Fatalf("old approval settled the replacement request: %+v", r)
	default:
	}
	if set.OpenCount(headless.FakeCameraID) != 0 {
		t.Fatal("old approval opened the camera")
	}
	if MediaPermission(cp.cfg.Profile.Prefs(), srv.URL, PermissionCamera) != profile.ToggleDefault {
		t.Fatal("old approval persisted a grant")
	}
	select {
	case <-newPrompt.Cancel:
		t.Fatal("old approval withdrew the new prompt")
	default:
	}
	newDecide(PermissionDecision{Allow: true})
	r := waitRes(t, newResult)
	if r.ErrName != "" || len(r.Tracks) != 1 {
		t.Fatalf("fresh approval failed: %+v", r)
	}
	for _, tr := range r.Tracks {
		tr.Stop()
	}
	waitOpen(t, set, headless.FakeCameraID, 0)
}
