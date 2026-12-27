package ui

import (
	"browser/engine"
	"browser/platform"
	"browser/platform/location"
	"browser/profile"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestLocationPrompt(t *testing.T) {
	h := startBrowse(t, Config{Home: "about:blank"})
	var rec decisionRec
	for _, precise := range []bool{false, true} {
		h.call(func() {
			h.b.permGotRequest(h.b.cur(), engine.PermissionRequest{TopOrigin: "https://example.test", Location: true, CanRemember: true}, rec.decide)
		})
		bb := h.permBubble()
		if bb == nil {
			t.Fatal("missing prompt")
		}
		h.agePerm()
		h.call(func() {
			if precise {
				h.b.permActivate(bb, bb.hit(centre(bb.camRect())))
			}
			h.b.permActivate(bb, "once")
		})
		results := rec.get()
		if len(results) == 0 {
			t.Fatal("missing choice")
		}
		d := results[len(results)-1]
		if !d.Allow || d.Remember || d.Precise != precise {
			t.Fatal(d)
		}
	}
}

type lifecycleLocation struct{ starts chan chan struct{} }

func (p lifecycleLocation) StartLocation(_, _ bool, _ func(location.Fix, int)) func() {
	stopped := make(chan struct{})
	p.starts <- stopped
	return func() { close(stopped) }
}

func TestLocationMobileLifecycle(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<script>navigator.geolocation.watchPosition(function(){},function(e){document.title='error '+e.code},{timeout:60000})</script>`)
	}))
	defer srv.Close()
	h := startBrowse(t, Config{Home: "about:blank", Profile: profile.OpenInMemory()})
	provider := lifecycleLocation{make(chan chan struct{}, 4)}
	prompts := make(chan struct{}, 4)
	errors := make(chan string, 4)
	var page *engine.Page
	h.call(func() {
		old := h.b.cur().page
		page = engine.NewPage(engine.Config{Profile: h.b.prof, ScriptingEnabled: true, Location: provider,
			OnPermissionRequest: func(_ engine.PermissionRequest, decide func(engine.PermissionDecision)) {
				prompts <- struct{}{}
				decide(engine.PermissionDecision{Allow: true})
			},
			OnTitle: func(s string) {
				if strings.HasPrefix(s, "error ") {
					errors <- s
				}
			},
		})
		h.b.cur().page = page
		old.Close()
	})
	page.Navigate(srv.URL)
	waitStart := func() chan struct{} {
		t.Helper()
		select {
		case s := <-provider.starts:
			return s
		case <-time.After(10 * time.Second):
			t.Fatal("watch did not start")
			return nil
		}
	}
	first := waitStart()
	h.call(func() { h.b.handleLifecycle(platform.LifecycleEvent{State: platform.LifecycleStopped}) })
	select {
	case <-first:
	case <-time.After(10 * time.Second):
		t.Fatal("watch did not pause")
	}
	h.call(func() { h.b.handleLifecycle(platform.LifecycleEvent{State: platform.LifecycleStarted}) })
	second := waitStart()
	if len(prompts) != 1 {
		t.Fatal("one-time grant prompted again")
	}
	select {
	case e := <-errors:
		t.Fatal(e)
	default:
	}
	h.call(func() {
		h.b.cur().url = srv.URL
		if err := h.b.setSitePermission(engine.PermissionLocation, profile.ToggleBlock); err != nil {
			t.Error(err)
		}
	})
	select {
	case <-second:
	case <-time.After(10 * time.Second):
		t.Fatal("site info block did not stop")
	}
}
