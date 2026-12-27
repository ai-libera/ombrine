package ui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"browser/engine"
	"browser/platform"
)

func TestPullRefreshGesture(t *testing.T) {
	for _, tc := range []struct {
		name   string
		dx, dy float64
		armed  bool
	}{
		{"below", 0, -127, false},
		{"threshold", 0, -128, true},
		{"past", 0, -180, true},
		{"horizontal", 200, -160, false},
		{"up", 0, 160, false},
		{"disabled", 0, -160, false},
		{"prevented", 0, -160, false},
		{"nested", 0, -160, false},
		{"pinch", 0, -160, false},
		{"cancel", 0, -160, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tab1 := &tab{}
			b := &Browser{tabs: []*tab{tab1}, scale: 2, w: 780, h: 1560, ch: 112}
			b.ph.on = true
			b.a11yp.media.ReducedMotion = true
			b.set.last.NoPullRefresh = tc.name == "disabled"
			s := &touchSeq{t: tab1, pan: consentPending,
				startRes: &engine.TouchAck{Allow: engine.TouchAllowAll, PullRefresh: tc.name != "nested"},
				firstRes: &engine.TouchAck{Prevented: tc.name == "prevented"},
				moveRes:  &engine.TouchAck{}}
			s.pull.possible = b.pullEnabled(tab1)
			s.pull.direction(tc.dx, tc.dy)
			s.pull.direction(0, -200)
			b.touchDecide(s)
			if s.pan == consentGranted {
				b.pullMove(s, 100, -tc.dy)
			}
			if tc.name == "cancel" || tc.name == "pinch" {
				e := platform.TouchEvent{Phase: platform.TouchCancel}
				if tc.name == "pinch" {
					e.Phase = platform.TouchStart
					e.Points = []platform.TouchPoint{gp(0, 0, 0), gp(1, 1, 1)}
					e.Changed = 1
				}
				b.checkPullContacts(s, e)
			}
			if b.tch.pull.armed != tc.armed {
				t.Fatalf("armed = %v", b.tch.pull.armed)
			}
			b.cancelPull(s)
			if b.tch.pull.t != nil {
				t.Error("reduced motion left a returning indicator")
			}
		})
	}
}

// The first move is below slop. Wait for its listener before crossing
// slop, so coalescing cannot hide a lost first acknowledgement.
func TestPullRefreshFirstMove(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!doctype html><meta name=viewport content="width=device-width"><title>ready</title>
 <body style="height:2000px"><script>
 addEventListener("touchmove",function(e){
 if(document.title=="ready"){e.preventDefault();document.title="claimed"}
 },{passive:false})</script>`)
	}))
	t.Cleanup(srv.Close)
	h := startTouch(t, 390, 780, 1, true, Config{Home: srv.URL + "/"})
	h.waitTitle("ready")
	waitUntil(t, "loaded", func() bool {
		var ready bool
		h.call(func() { ready = !h.b.cur().loading })
		return ready
	})
	send := func(e platform.TouchEvent) { h.call(func() { h.b.handle(e) }) }
	send(gev(platform.TouchStart, 0, 0, gp(0, 180, 180)))
	send(gev(platform.TouchMove, 16, -1, gp(0, 180, 182)))
	h.waitTitle("claimed")
	send(gev(platform.TouchMove, 32, -1, gp(0, 180, 270)))
	var pan consent
	waitUntil(t, "pan decision", func() bool {
		h.call(func() { pan = h.b.tch.seq.pan })
		return pan != consentPending
	})
	if pan != consentDenied {
		t.Errorf("pan decision %v after preventDefault", pan)
	}
	send(gev(platform.TouchEnd, 48, 0, gp(0, 180, 270)))
}
