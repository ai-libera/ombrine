package webapi

import (
	"net/url"
	"runtime"
	"testing"
	"time"
	"weak"

	"browser/dom"
	"browser/js"
	"browser/media/mse"
	"browser/media/support"
)

// TestNetRequestLoadReqTopLevel verifies that netRequest.loadReq preserves
// r.topURL (falling back to r.docURL only when r.topURL is nil), so cross-site
// iframe requests are not treated as first-party.
func TestNetRequestLoadReqTopLevel(t *testing.T) {
	docU, _ := url.Parse("https://frame.example/sub")
	topU, _ := url.Parse("https://top.example/")
	reqU, _ := url.Parse("https://frame.example/api")

	r := &netRequest{url: reqU, docURL: docU, topURL: topU}
	lr := r.loadReq()
	if lr.TopLevel == nil || lr.TopLevel.String() != topU.String() {
		t.Fatalf("loadReq().TopLevel = %v, want %v", lr.TopLevel, topU)
	}

	rNoTop := &netRequest{url: reqU, docURL: docU}
	lr2 := rNoTop.loadReq()
	if lr2.TopLevel == nil || lr2.TopLevel.String() != docU.String() {
		t.Fatalf("loadReq() without topURL: TopLevel = %v, want %v", lr2.TopLevel, docU)
	}
}

// TestMediaGCUnrevokedMediaSourceDetachesOnCollect verifies that a removed,
// idle media element attached to a MediaSource whose object URL was never
// revoked is still GC-collected, closes its player, and detaches the
// MediaSource (releasing its SourceBuffers).
func TestMediaGCUnrevokedMediaSourceDetachesOnCollect(t *testing.T) {
	posted := make(chan func(), 16)
	w := &Window{
		media:         &mediaState{},
		rt:            js.New(),
		eventWrappers: map[*dom.Event]*js.Object{},
	}
	w.host = &mediaGCTestHost{post: func(fn func()) { posted <- fn }}

	ms := &mediaSource{w: w, readyState: "closed", duration: 0}
	msURL := w.registerMediaSourceURL(ms)
	t.Cleanup(func() { revokeMediaSourceURL(msURL) })

	var wm weak.Pointer[mediaEl]
	var res *mediaRes
	func() {
		m, weakM, r := newTestMediaEl(w, false)
		wm, res = weakM, r
		m.attachMediaSource(ms)
		m.setPlayerRes(m.player)
		f, essence, codecs := support.MSEContainer("video/webm")
		sb := mse.New(essence, codecs, f)
		sb.SetBudget(w.mseBudget())
		ms.buffers = append(ms.buffers, &sourceBuffer{w: w, ms: ms, sb: sb, mode: "segments"})
		m.review()
	}()

	if !gcWaitUntil(func() bool { return wm.Value() == nil && res.player.Load() == nil }) {
		t.Fatalf("removed media element with unrevoked MediaSource URL was not collected (live=%v player=%v)",
			wm.Value() != nil, res.player.Load() != nil)
	}

	// Drain tasks posted by the cleanup (e.g. ms.detach), allowing the
	// cleanup goroutine to finish posting after clearing res.player.
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	for ms.readyState != "closed" || len(ms.buffers) != 0 {
		select {
		case fn := <-posted:
			fn()
		case <-deadline.C:
			t.Fatalf("timed out waiting for MediaSource detach: readyState=%q buffers=%d", ms.readyState, len(ms.buffers))
		}
	}
	runtime.KeepAlive(w)
}

// mediaGCTestHost is a minimal Host stub capturing PostTask calls for
// TestMediaGCUnrevokedMediaSourceDetachesOnCollect.
type mediaGCTestHost struct {
	Host
	post func(func())
}

func (h *mediaGCTestHost) PostTask(_ string, fn func()) {
	if h.post != nil {
		h.post(fn)
	}
}

func (h *mediaGCTestHost) Console(string, string) {}

func (h *mediaGCTestHost) Now() time.Time { return time.Now() }
