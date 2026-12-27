package engine

import (
	"fmt"
	"image"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestTextViewNavigation(t *testing.T) {
	t.Parallel()
	var extra atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		switch r.URL.Path {
		case "/README.md":
			fmt.Fprint(w, "# Hello\n\n![badge](/badge.png)\n\n<script>alert(1)</script>")
		case "/main.go":
			fmt.Fprint(w, "package main\nfunc main() {}")
		default:
			extra.Add(1)
		}
	}))
	defer server.Close()
	tp := newTestPage(t, true, func(c *Config) { c.OnFavicon = func(image.Image) {} })
	for path, id := range map[string]string{"/README.md": "md-1", "/main.go": "L2"} {
		tp.load(server.URL + path)
		tp.do(func(d *Doc) {
			if d.Document().GetElementByID(id) == nil || d.Document().ScriptingEnabled {
				t.Errorf("%s missing inert preview %s", path, id)
			}
		})
	}
	if n := extra.Load(); n != 0 {
		t.Errorf("%d unexpected requests", n)
	}
}

func TestTextViewActions(t *testing.T) {
	t.Parallel()
	var loads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/badge.png" {
			loads.Add(1)
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/markdown")
		fmt.Fprint(w, "# Title\n\n![badge](/badge.png) needle")
	}))
	defer server.Close()
	rec := &findRec{}
	tp := newTestPage(t, true, func(c *Config) { c.OnFind = rec.add })
	tp.load(server.URL + "/document")
	wantFind(t, "preview", tp.find(rec, "needle", FindOptions{}), 1, 1)
	tp.StopFind(false)
	if out, _, err := tp.PrintToPDF(t.Context(), PrintSettings{PaperWidth: PaperA4W, PaperHeight: PaperA4H}); err != nil || len(out) == 0 {
		t.Errorf("print: %v", err)
	}
	if loads.Load() != 0 {
		t.Fatal("image loaded without activation")
	}
	tp.click("tv-raw")
	tp.idle()
	tp.click("tv-wrap")
	tp.idle()
	tp.click("tv-tabs")
	tp.idle()
	tp.do(func(d *Doc) {
		l := d.Document().GetElementByID("L1")
		if l == nil || l.TextContent() != "# Title" || !l.Parent.HasClass("t8") || !l.Parent.HasClass("nowrap") {
			t.Error("raw controls or line text")
		}
	})
	tp.click("tv-raw")
	tp.idle()
	tp.click("tv-images")
	tp.idle()
	if n := loads.Load(); n != 1 {
		t.Errorf("got %d image loads", n)
	}
}

func TestTextViewMIME(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/html.md":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<p id=original>page</p>")
		case "/style.md":
			w.Header().Set("Content-Type", "text/css")
			fmt.Fprint(w, "# title")
		default:
			w.Header().Set("Content-Type", "text/x-markdown")
			fmt.Fprint(w, "# title")
		}
	}))
	defer server.Close()
	tp := newTestPage(t, false)
	for path, id := range map[string]string{"/html.md": "original", "/style.md": "L1", "/noextension": "md-1"} {
		tp.load(server.URL + path)
		tp.do(func(d *Doc) {
			if d.Document().GetElementByID(id) == nil {
				t.Errorf("%s missing %s", path, id)
			}
		})
	}
}
