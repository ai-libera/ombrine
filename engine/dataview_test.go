package engine

import (
	"image"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"browser/netload"
	"browser/platform"
)

func TestDataPreview(t *testing.T) {
	t.Parallel()
	for ct, body := range map[string]string{
		"application/xml":          `<data>&lt;img src=/extra&gt;</data>`,
		"text/csv":                 "a,b\n1,<img src=/extra>",
		"text/json":                `{"a":1}`,
		"application/problem+json": `{"a":"<img src=/extra>","a":9007199254740993}`,
	} {
		t.Run(ct, func(t *testing.T) {
			var hits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				w.Header().Set("Content-Type", ct)
				w.Header().Set("Link", "</extra>; rel=preload; as=image")
				w.Write([]byte(body))
			}))
			defer srv.Close()
			tp := newTestPage(t, true, func(c *Config) { c.OnFavicon = func(image.Image) {} })
			tp.load(srv.URL)
			tp.do(func(d *Doc) {
				if d.ds.doc.GetElementByID("dv-output") == nil || d.ds.scripting || d.ds.textView != nil {
					t.Error("missing inert viewer")
					return
				}
				d.ds.previewAction("headers")
				if !strings.Contains(d.ds.doc.GetElementByID("dv-output").TextContent(), "Content-Type") {
					t.Error("headers")
				}
				d.ds.previewAction("raw")
				if !strings.Contains(d.ds.doc.GetElementByID("dv-output").TextContent(), body) {
					t.Error("raw")
				}
			})
			if hits.Load() != 1 {
				t.Errorf("%d requests", hits.Load())
			}
		})
	}
}

func TestDataRouting(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ ct, body string }{
		{"application/rss+xml", "<rss/>"},
		{"application/atom+xml", "<feed/>"},
		{"image/svg+xml", "<svg/>"},
		{"application/xhtml+xml", "<html/>"},
		{"application/xml", `<?xml-stylesheet type="text/css" href="style.css"?><x/>`},
		{"text/xml", `<svg xmlns="http://www.w3.org/2000/svg"/>`},
	} {
		if previewType(&netload.Response{ContentType: c.ct, Body: []byte(c.body)}) != "" {
			t.Fatal(c)
		}
	}
	if inlineTable(&netload.Response{ContentType: "text/csv", Header: http.Header{"Content-Disposition": {"attachment"}}}) {
		t.Fatal("attachment")
	}
}

func TestViewerBudget(t *testing.T) {
	body := `{"value":7}` + strings.Repeat(" ", 256<<10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(body))
	}))
	defer srv.Close()
	start := previewBytes.Load()
	t.Run("moderate", func(t *testing.T) {
		tp := newTestPage(t, false)
		tp.load(srv.URL)
		tp.do(func(d *Doc) {
			v := d.ds.preview
			if v == nil || v.View == nil || v.weight > 4<<20 || v.weight < int64(len(body)) || d.ds.bfHostBytes() < v.weight {
				t.Errorf("excessive or missing weight: %+v", v)
			}
		})
	})
	t.Run("full", func(t *testing.T) {
		previewBytes.Add(256 << 20)
		t.Cleanup(func() { previewBytes.Add(-(256 << 20)) })
		m, _ := newDownloadManager(t)
		tp := newTestPage(t, false, func(c *Config) { c.Downloads = m })
		tp.load(srv.URL + "/test.json")
		tp.do(func(d *Doc) {
			ds := d.ds
			save, _ := ds.doc.QuerySelector(`button[data-action="save"]`)
			out := ds.doc.GetElementByID("dv-output")
			if save == nil || out == nil || !strings.Contains(out.TextContent(), "value") || ds.doc.GetElementByID("dv-filter") != nil {
				t.Error("expected source and Save")
				return
			}
			ds.win.DispatchEvent(save, mouseEvent("click", true, true, &MouseDetail{}, "PointerEvent"))
			if len(m.List()) != 0 {
				t.Error("untrusted Save")
			}
			ds.click(save, &MouseDetail{})
		})
		if !t.Failed() && readDownload(t, waitDownloads(t, m, 1)[0]) != body {
			t.Error("Save changed bytes")
		}
	})
	if previewBytes.Load() != start {
		t.Error("leaked viewer reservation")
	}
}

func TestViewerFrame(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`<iframe src="/x-ndjson"></iframe><iframe src="/jsonl"></iframe>`))
			return
		}
		w.Header().Set("Content-Type", "application"+r.URL.Path+"; charset=windows-1252")
		w.Write([]byte(`{"a":"é"}`))
	}))
	defer srv.Close()
	tp := newTestPage(t, false)
	tp.load(srv.URL)
	tp.do(func(d *Doc) {
		children := d.ds.childFrames()
		if len(children) != 2 {
			t.Errorf("got %d frames", len(children))
		}
		for _, f := range children {
			if f.preview != nil || f.doc.Body() == nil || !strings.Contains(f.doc.Body().TextContent(), "é") {
				t.Errorf("missing UTF-8 source in %s", f.url)
			}
		}
	})
}

func TestViewerControls(t *testing.T) {
	t.Parallel()
	const body = `{"a":1,"b":2}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(body))
	}))
	defer srv.Close()
	clip := &memClipboard{}
	tp := newTestPage(t, false, func(c *Config) { c.Clipboard = clip })
	tp.load(srv.URL)
	tp.do(func(d *Doc) {
		ds := d.ds
		key := func(k string) { ds.handleKey(platform.KeyEvent{Down: true, Key: k}) }
		for _, tc := range []struct{ id, value, want string }{
			{"dv-filter", "b", "dv-2"},
			{"dv-depth", "2", "dv-0"},
		} {
			in := ds.doc.GetElementByID(tc.id)
			if in == nil {
				t.Error(tc.id)
				return
			}
			ds.focus(in, true)
			_ = in.SetValue(tc.value)
			key("Enter")
			if f := ds.doc.Focused(); f == nil || f.GetAttr("id") != tc.want {
				t.Errorf("Enter in %s", tc.id)
				return
			}
		}
		for _, tc := range []struct{ key, id string }{{"End", "dv-2"}, {"Home", "dv-0"}, {"ArrowDown", "dv-1"}} {
			key(tc.key)
			if f := ds.doc.Focused(); f == nil || f.GetAttr("id") != tc.id {
				t.Errorf("focus after %s", tc.key)
			}
		}
		copyButton, _ := ds.doc.QuerySelector(`button[data-action="path"]`)
		if copyButton == nil {
			t.Error("missing Copy path")
			return
		}
		ds.click(copyButton, &MouseDetail{})
		if clip.s != "$.a" {
			t.Errorf("clipboard %q", clip.s)
		}
	})
	tp.load("view-source:" + srv.URL)
	tp.do(func(d *Doc) {
		if d.ds.preview != nil || !strings.Contains(d.ds.doc.Body().TextContent(), body) {
			t.Error("view-source")
		}
	})
	text := newTestPage(t, false, func(c *Config) { c.TextMode = true })
	text.load(srv.URL)
	text.do(func(d *Doc) {
		out := d.ds.doc.GetElementByID("dv-output")
		if out == nil || !strings.Contains(out.TextContent(), "\n  \"a\": 1") {
			t.Error("expected indented text")
		}
	})
}

func TestViewerLocalFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	tp := newTestPage(t, false)
	for ext, body := range map[string]string{"csv": "a,b\n1,2", "tsv": "a\tb\n1\t2", "ndjson": "1\n2", "jsonl": "1\n2"} {
		path := filepath.Join(dir, "data."+ext)
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		tp.load(netload.FilePathToURL(path))
		tp.do(func(d *Doc) {
			if d.ds.doc.GetElementByID("dv-filter") == nil {
				t.Errorf("missing viewer for %s", ext)
			}
		})
	}
}

func TestViewerTableBudget(t *testing.T) {
	previewBytes.Add(previewLimit)
	t.Cleanup(func() { previewBytes.Add(-previewLimit) })
	const row = "日本語\t1\n"
	body := strings.Repeat(row, 100)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/tab-separated-values")
		w.Write([]byte(body))
	}))
	defer srv.Close()
	tp := newTestPage(t, false)
	tp.load(srv.URL)
	tp.do(func(d *Doc) {
		out := d.ds.doc.GetElementByID("dv-output")
		if out == nil || d.ds.doc.GetElementByID("dv-filter") != nil || !strings.Contains(out.TextContent(), strings.TrimSpace(body)) {
			t.Error("expected intact UTF-8 TSV source at full budget")
		}
	})
}

func TestViewerSaveFilename(t *testing.T) {
	t.Parallel()
	const body = "name,value\r\ncafé,42\r\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/csv")
		w.Header().Set("Content-Disposition", `inline; filename="report-2026.csv"`)
		w.Write([]byte(body))
	}))
	defer srv.Close()
	m, _ := newDownloadManager(t)
	tp := newTestPage(t, false, func(c *Config) { c.Downloads = m })
	tp.load(srv.URL + "/export?id=42")
	tp.do(func(d *Doc) {
		save, _ := d.ds.doc.QuerySelector(`button[data-action="save"]`)
		if save == nil {
			t.Error("missing Save")
			return
		}
		d.ds.click(save, &MouseDetail{})
	})
	if t.Failed() {
		return
	}
	item := waitDownloads(t, m, 1)[0]
	if item.Name != "report-2026.csv" || readDownload(t, item) != body {
		t.Errorf("saved %q, want report-2026.csv with original bytes", item.Name)
	}
}
