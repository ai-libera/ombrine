package engine

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"browser/dom"
	"browser/netload"
	"browser/profile"
)

func TestBookRouting(t *testing.T) {
	t.Parallel()
	r := &netload.Response{URL: &url.URL{Path: "/example.epub"}, Status: 200}
	for _, ct := range []string{"text/html", "application/xhtml+xml", "application/json", "image/png"} {
		r.ContentType = ct
		if bookType(r) != "" {
			t.Error(ct)
		}
	}
	r.ContentType = "application/epub+zip"
	for _, status := range []int{199, 204, 205, 302, 404, 500} {
		r.Status = status
		if bookType(r) != "" {
			t.Error(status)
		}
	}
	r.Status = 200
	r.Header = http.Header{"Content-Disposition": {"attachment"}}
	if !mustDownload(r) {
		t.Error("attachment intercepted")
	}
}

func TestBookWebPages(t *testing.T) {
	t.Parallel()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/":
			io.WriteString(w, `<iframe src="/page.epub"></iframe><iframe src="/missing.fb2"></iframe><iframe src="/book.fb2"></iframe>`)
			return
		case "/missing.fb2":
			w.WriteHeader(404)
		case "/book.fb2":
			w.Header().Set("Content-Type", "application/fb2+xml")
			io.WriteString(w, "<FictionBook><body>Private</body></FictionBook>")
			return
		}
		io.WriteString(w, `<p id="page">Web page</p>`)
	}))
	t.Cleanup(s.Close)
	tp := newTestPage(t, true)
	for _, path := range []string{"/page.epub", "/missing.fb2"} {
		tp.load(s.URL + path)
		tp.do(func(d *Doc) {
			if d.Document().GetElementByID("page") == nil || d.ds.archived() {
				t.Error(path)
			}
		})
	}
	tp.load(s.URL + "/")
	tp.do(func(d *Doc) {
		if len(d.ds.frames) != 3 {
			t.Error("missing frames")
		}
		for el, child := range d.ds.frames {
			if el.GetAttr("src") == "/book.fb2" {
				if child.book != nil || strings.Contains(child.doc.DocumentElement().TextContent(), "Private") {
					t.Error("book in frame")
				}
			} else if child.doc.GetElementByID("page") == nil {
				t.Error(el.GetAttr("src"))
			}
		}
	})
	dir := filepath.Join(t.TempDir(), "example.epub")
	if e := os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(dir, "chapter.txt"), nil, 0600); e != nil {
		t.Fatal(e)
	}
	tp.load(netload.FilePathToURL(dir))
	tp.do(func(d *Doc) {
		if !strings.Contains(d.Document().DocumentElement().TextContent(), "chapter.txt") {
			t.Error("missing directory listing")
		}
	})
}

func TestBookCSP(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	if e := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 9, 7))); e != nil {
		t.Fatal(e)
	}
	var requests atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/x-fictionbook+xml")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; report-uri /report")
		fmt.Fprintf(w, `<FictionBook><body><section><title>Winter</title><image href="#cover"/></section></body><binary id="cover">%s</binary></FictionBook>`, base64.StdEncoding.EncodeToString(buf.Bytes()))
	}))
	t.Cleanup(s.Close)
	tp := newTestPage(t, true)
	tp.load(s.URL + "/book.fb2")
	tp.do(func(d *Doc) {
		main := d.Document().GetElementByID("book-text")
		if main == nil {
			t.Error("no book")
			return
		}
		if _, ok := d.Layout().BorderBox(d.Document().GetElementByID("book-outline")); ok {
			t.Error("outline visible initially")
		}
		loaded := false
		main.Walk(func(n *dom.Node) bool {
			if n.IsHTMLElement("img") {
				box, ok := d.Layout().BorderBox(n)
				loaded = ok && box.W() == 9 && box.H() == 7
			}
			return true
		})
		if !loaded {
			t.Error("missing image")
		}
	})
	tp.click("book-toc")
	tp.idle()
	tp.do(func(d *Doc) {
		if _, ok := d.Layout().BorderBox(d.Document().GetElementByID("book-outline")); !ok {
			t.Error("outline hidden")
		}
	})
	if requests.Load() != 1 {
		t.Errorf("%d requests", requests.Load())
	}
}

func TestBookClearHistory(t *testing.T) {
	t.Parallel()
	prof := profile.OpenInMemory()
	if e := prof.Prefs().SetExtra("bookPositions", []byte(`[{"Key":"book","Y":20}]`)); e != nil {
		t.Fatal(e)
	}
	clearBrowsingData(prof, nil, map[string]bool{"history": true}, time.Time{})
	if len(prof.Prefs().Extra("bookPositions")) != 0 {
		t.Error("position retained")
	}
}

func TestBookRecentHistory(t *testing.T) {
	t.Parallel()
	prof := profile.OpenInMemory()
	if e := prof.Prefs().SetExtra("bookPositions", []byte(`[{"Key":"old","Saved":"2025-01-01T00:00:00Z"},{"Key":"recent","Saved":"2026-01-01T00:00:00Z"}]`)); e != nil {
		t.Fatal(e)
	}
	clearBrowsingData(prof, nil, map[string]bool{"history": true}, time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC))
	if a := bookPositions(prof); len(a) != 1 || a[0].Key != "old" {
		t.Error(a)
	}
}
