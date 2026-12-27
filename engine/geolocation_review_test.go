package engine

import (
	"browser/profile"
	"testing"
)

func TestLocationReviewCrossOriginGrant(t *testing.T) {
	child := newServer(t, map[string]string{"/": "<p>third party"})
	srv := newServer(t, map[string]string{"/": `<iframe id=b allow=geolocation src="` + child.URL + `/"></iframe>`})
	cp := newCapPage(t, true)
	cp.load(srv.URL + "/")
	cp.waitFor("frame", func(d *Doc) bool { return docAt(d, "b") != nil })
	if err := SetLocationPermission(cp.prefStore(), srv.URL, profile.ToggleAllow, true); err != nil {
		t.Fatal(err)
	}
	cp.do(func(d *Doc) {
		frame := docAt(d, "b")
		if frame.org.SameOrigin(d.ds.org) {
			t.Fatal("expected distinct origins")
		}
		if state := frame.permState(featLocation); state != "denied" {
			t.Errorf("third party with no user grant: got %q, want denied", state)
		}
	})
	if err := SetLocationPermission(cp.prefStore(), srv.URL, profile.Toggle(""), false); err != nil {
		t.Fatal(err)
	}
	cp.do(func(d *Doc) {
		dp := cp.capt.docPerm(d.ds)
		if dp == nil {
			t.Fatal("missing document permission state")
		}
		dp.granted[featLocation] = true
		if state := docAt(d, "b").permState(featLocation); state != "denied" {
			t.Fatalf("one-time grant leaked: %s", state)
		}
	})
}
