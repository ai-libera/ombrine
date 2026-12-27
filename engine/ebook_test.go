package engine

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"browser/dom"
	"browser/netload"
	"browser/profile"
)

func TestBookNavigation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ path, mime string }{
		{"/book", "application/epub+zip"},
		{"/one.epub", "application/octet-stream"},
		{"/one.FB2", "application/octet-stream"},
	} {
		if mustDownload(&netload.Response{URL: &url.URL{Path: tc.path}, Status: 200, ContentType: tc.mime}) {
			t.Errorf("%s (%s) forced download", tc.path, tc.mime)
		}
	}
}

func TestBookViewer(t *testing.T) {
	t.Parallel()
	for _, private := range []bool{false, true} {
		prof := profile.OpenInMemory()
		if private {
			prof = profile.OpenPrivate(profile.Prefs{}, nil)
		}
		var requests atomic.Int32
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			if r.URL.Path == "/one.fb2" {
				w.Header().Set("Content-Type", "application/fb2+xml")
				io.WriteString(w, `<FictionBook><body><section><title>Winter</title><script src="/x.js">bad()</script><image href="/img.png"/><form><input/></form>`+strings.Repeat("<p>Snow fell.</p>", 80)+`</section></body></FictionBook>`)
				return
			}
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, "<title>Other</title>")
		}))
		t.Cleanup(s.Close)
		tp := newTestPage(t, true, withProfile(prof))
		tp.load(s.URL + "/one.fb2")
		tp.do(func(d *Doc) {
			ds := d.ds
			if ds.book == nil || !ds.org.IsOpaque() || ds.scripting || !ds.archived() || !ds.sandbox.on {
				t.Error("expected a sandboxed book")
			}
			if _, ok := ds.win.(nullWindow); !ok {
				t.Error("script realm")
			}
			text := ds.doc.GetElementByID("book-text")
			if text == nil || strings.Count(text.TextContent(), "Snow fell.") != 80 || strings.Contains(text.TextContent(), "bad()") {
				t.Error("wrong book text")
			}
			if _, ok := d.Layout().BorderBox(text); !ok {
				t.Error("missing layout")
			}
		})
		if reqs := requests.Load(); reqs != 1 {
			t.Errorf("requests: %v", reqs)
		}
		tp.click("book-larger")
		tp.idle()
		tp.do(func(d *Doc) {
			if !d.Document().DocumentElement().HasClass("fs-4") {
				t.Error("size button")
			}
		})
		tp.key("ArrowRight", 0)
		tp.idle()
		tp.do(func(d *Doc) {
			if _, y := d.Scroll(); y <= 0 {
				t.Error("no page step")
			}
		})
		tp.click("book-theme")
		tp.idle()
		tp.do(func(d *Doc) {
			if !d.Document().DocumentElement().HasClass("t-sepia") {
				t.Error("auto theme did not switch to sepia")
			}
		})
		tp.load(s.URL + "/other")
		if (len(prof.Prefs().Extra("bookPositions")) == 0) != private {
			t.Error("position privacy")
		}
		tp.load(s.URL + "/one.fb2")
		tp.do(func(d *Doc) {
			if _, y := d.Scroll(); (y == 0) != private {
				t.Errorf("restored %v in private=%v", y, private)
			}
		})
	}
}

func TestBookFile(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "example.fb2")
	if e := os.WriteFile(path, []byte(`<FictionBook><body><section><p>A red sail.</p></section><section><p>A blue sail.</p></section></body></FictionBook>`), 0600); e != nil {
		t.Fatal(e)
	}
	rec := &findRec{}
	tp := newTestPage(t, true, func(c *Config) { c.OnFind = rec.add })
	tp.load(netload.FilePathToURL(path))
	wantFind(t, "two sections", tp.find(rec, "sail", FindOptions{}), 1, 2)
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	if data, _, e := tp.PrintToPDF(ctx, PrintSettings{}); e != nil || len(data) == 0 {
		t.Errorf("print %d bytes: %v", len(data), e)
	}
}

// A small illustrated publication, with deterministic RGB noise for
// the larger benchmark so ZIP and PNG cannot compress it away.
func illustratedBook(t testing.TB, width, height int) string {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	write := func(name string) io.Writer {
		f, e := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if e != nil {
			t.Fatal(e)
		}
		return f
	}
	io.WriteString(write("mimetype"), "application/epub+zip")
	io.WriteString(write("META-INF/container.xml"), `<container><rootfiles><rootfile full-path="package.opf"/></rootfiles></container>`)
	io.WriteString(write("package.opf"), `<package version="3.0"><metadata><dc:title>Winter</dc:title></metadata><manifest><item id="a" href="a.xhtml"/><item id="b" href="b.xhtml"/></manifest><spine><itemref idref="a"/><itemref idref="b"/></spine></package>`)
	io.WriteString(write("a.xhtml"), `<html><body><p>Snow fell.</p><img src="0.png"/><img src="1.png"/></body></html>`)
	io.WriteString(write("b.xhtml"), `<html><body><p>The wind rose.</p><img src="2.png"/><img src="3.png"/></body></html>`)
	rng := rand.New(rand.NewSource(42))
	for i := range 4 {
		im := image.NewRGBA(image.Rect(0, 0, width, height))
		rng.Read(im.Pix)
		for j := 3; j < len(im.Pix); j += 4 {
			im.Pix[j] = 255
		}
		if e := png.Encode(write(fmt.Sprintf("%d.png", i)), im); e != nil {
			t.Fatal(e)
		}
	}
	if e := z.Close(); e != nil {
		t.Fatal(e)
	}
	name := filepath.Join(t.TempDir(), "winter.epub")
	if e := os.WriteFile(name, buf.Bytes(), 0600); e != nil {
		t.Fatal(e)
	}
	t.Logf("%d bytes", buf.Len())
	return netload.FilePathToURL(name)
}

func TestBookSpineLayout(t *testing.T) {
	t.Parallel()
	tp := newTestPage(t, true)
	tp.load(illustratedBook(t, 8, 8))
	tp.do(func(d *Doc) {
		main := d.Document().GetElementByID("book-text")
		if main == nil || main.TextContent() != "WinterSnow fell.The wind rose." {
			t.Error("wrong spine text")
			return
		}
		var ys []float64
		main.Walk(func(n *dom.Node) bool {
			if n.IsHTMLElement("img") {
				box, ok := d.Layout().BorderBox(n)
				if !ok || box.W() != 8 || box.H() != 8 {
					t.Errorf("image box %v", box)
				}
				ys = append(ys, box.Min.Y)
			}
			return true
		})
		if len(ys) != 4 || ys[0] != ys[1] || ys[2] != ys[3] || ys[0] >= ys[2] {
			t.Errorf("image rows %v", ys)
		}
	})
}

func BenchmarkBookOpen(b *testing.B) {
	u := illustratedBook(b, 640, 680)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p := NewPage(Config{Width: 800, Height: 600, OnFrame: func(*image.RGBA, image.Rectangle) {}})
		ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
		p.Navigate(u)
		_, e := p.Screenshot(ctx)
		ok := false
		p.Do(ctx, func(d *Doc) { ok = d.Document().GetElementByID("book-text") != nil })
		cancel()
		p.Close()
		if e != nil || !ok {
			b.Fatalf("open %v, screenshot %v", ok, e)
		}
	}
}
