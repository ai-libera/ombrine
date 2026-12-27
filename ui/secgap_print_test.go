package ui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"browser/platform"
	"browser/platform/headless"
	"browser/profile"
)

// FILE-02 / PS-7: printing from a private window does not leak the page
// title to the OS/IPP print spooler, while regular windows send the title.
func TestSecGapPrivatePrintJobTitleRedacted(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<!doctype html><title>Secret Medical Record</title><p>body</p>"))
	}))
	defer srv.Close()

	runCase := func(private bool) PrintJob {
		jobs := make(chan PrintJob, 4)
		oldAsk, oldPrinters, oldDelay := printAskWhere, Printers, printActivationDelay
		printAskWhere = false
		printActivationDelay = 0
		Printers = func(ctx context.Context) ([]PrintDestination, error) {
			return []PrintDestination{{
				ID: "ipp:office", Name: "Office laser", MaxCopies: 10,
				Send: func(ctx context.Context, pdf []byte, job PrintJob) error {
					jobs <- job
					return nil
				},
			}}, nil
		}
		defer func() { printAskWhere, Printers, printActivationDelay = oldAsk, oldPrinters, oldDelay }()

		dir := t.TempDir()
		prefs := profile.DefaultPrefs()
		prefs.DownloadDir = dir
		var prof *profile.Profile
		if private {
			prof = profile.OpenPrivate(prefs, nil)
		} else {
			prof = profile.OpenInMemoryWithPrefs(prefs, nil)
		}
		if err := prof.Prefs().SetExtra(prefsPrintKey, []byte(`{"dest":"ipp:office"}`)); err != nil {
			t.Fatal(err)
		}
		win := headless.New(1000, 700)
		h := &printHarness{t: t, win: win, dir: dir, done: make(chan error, 1),
			img: win.Image, inj: func(e platform.Event) { win.Inject(e) }}
		started := make(chan *Browser, 1)
		go func() {
			h.done <- run(Config{Window: win, Home: srv.URL + "/", Profile: prof, Private: private, Scripting: true, Quiet: true}, func(b *Browser) { started <- b })
		}()
		h.b = <-started
		defer h.quit()

		printWaitFor(t, "title", func() bool { return strings.Contains(win.Title(), "Secret Medical Record") })
		h.key("p", "p", accelMod())
		printWaitFor(t, "preview ready", func() bool {
			var ok bool
			printOnUI(h.b, func() {
				p := h.b.cur().print
				ok = p != nil && !p.loading && len(p.pages) > 0 && len(p.dests) > 1 && p.dests[p.destIdx].ID == "ipp:office"
			})
			return ok
		})
		h.key("Enter", "", 0)
		select {
		case job := <-jobs:
			return job
		case <-time.After(10 * time.Second):
			t.Fatal("timed out waiting for print job")
			return PrintJob{}
		}
	}

	privJob := runCase(true)
	if strings.Contains(privJob.Title, "Secret") {
		t.Fatalf("private print job leaked title: %q", privJob.Title)
	}
	if privJob.Title != "Document" {
		t.Fatalf("private print job title = %q, want %q", privJob.Title, "Document")
	}

	regJob := runCase(false)
	if !strings.Contains(regJob.Title, "Secret Medical Record") {
		t.Fatalf("regular print job title = %q, want Secret Medical Record", regJob.Title)
	}
}

// FILE-02: direct Save as PDF (when save dialog is skipped) applies Mark of
// the Web with the page URL in regular windows and "" in private windows.
func TestSecGapDirectSaveAsPDFMarksMOTW(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<!doctype html><title>sec3 direct pdf</title><p>hello</p>"))
	}))
	defer srv.Close()

	var mu sync.Mutex
	var marks [][2]string
	oldMark := markSavedFromWeb
	markSavedFromWeb = func(path, src string) {
		mu.Lock()
		marks = append(marks, [2]string{path, src})
		mu.Unlock()
	}
	defer func() { markSavedFromWeb = oldMark }()

	oldAsk, oldPrinters, oldDelay := printAskWhere, Printers, printActivationDelay
	printAskWhere = false
	Printers = nil
	printActivationDelay = 0
	defer func() { printAskWhere, Printers, printActivationDelay = oldAsk, oldPrinters, oldDelay }()

	dir := t.TempDir()
	prefs := profile.DefaultPrefs()
	prefs.DownloadDir = dir
	prof := profile.OpenInMemoryWithPrefs(prefs, nil)
	win := headless.New(1000, 700)
	h := &printHarness{t: t, win: win, dir: dir, done: make(chan error, 1),
		img: win.Image, inj: func(e platform.Event) { win.Inject(e) }}
	started := make(chan *Browser, 1)
	go func() {
		h.done <- run(Config{Window: win, Home: srv.URL + "/doc.html", Profile: prof, Scripting: true, Quiet: true}, func(b *Browser) { started <- b })
	}()
	h.b = <-started
	defer h.quit()

	printWaitFor(t, "title", func() bool { return strings.Contains(win.Title(), "sec3 direct pdf") })
	h.key("p", "p", accelMod())
	printWaitFor(t, "preview ready", func() bool {
		var ok bool
		printOnUI(h.b, func() {
			p := h.b.cur().print
			ok = p != nil && !p.loading && len(p.pages) > 0
		})
		return ok
	})
	h.key("Enter", "", 0)
	printWaitFor(t, "motw marked", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(marks) > 0
	})
	mu.Lock()
	defer mu.Unlock()
	if !strings.HasSuffix(marks[0][0], ".pdf") {
		t.Fatalf("marked path = %q, want .pdf", marks[0][0])
	}
	if marks[0][1] != srv.URL+"/doc.html" {
		t.Fatalf("MOTW src = %q, want %q", marks[0][1], srv.URL+"/doc.html")
	}
}
