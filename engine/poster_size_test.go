package engine

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"browser/media/mediatest"
)

func TestPosterIntrinsicSize(t *testing.T) {
	t.Parallel()
	mediatest.Register()
	file := mediatest.File(mediatest.Spec{Video: true, W: 64, H: 32, FPS: 10, Duration: 3 * time.Second})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/m.fake" {
			w.Header().Set("Content-Type", "video/x-fake")
			w.Write(file)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<!doctype html><video id=v preload=auto src="/m.fake" poster="data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='102' height='77'%3E%3C/svg%3E"></video>`))
	}))
	defer srv.Close()
	tp := newWebPage(t)
	tp.load(srv.URL)
	tp.waitFor("metadata", func(d *Doc) bool {
		st, _ := d.ds.mediaWin().MediaElementState(d.Document().GetElementByID("v"))
		return st.VideoWidth == 64
	})
	wantJS(t, tp, "[v.videoWidth,v.offsetWidth,v.offsetHeight]", "[64,102,77]")
}
