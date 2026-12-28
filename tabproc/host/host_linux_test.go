//go:build linux && !android && !nogpu

package host

import (
	"fmt"
	"image"
	"image/color"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"browser/netload"
	"browser/platform/helper"
	"browser/platform/sandbox"
	"browser/tabproc/proto"
	_ "browser/tabproc/tab" // the tab process's main
)

func TestMain(m *testing.M) {
	sandbox.RunIfChild()
	os.Exit(m.Run())
}

func skipUnavailable(t *testing.T) {
	t.Helper()
	if _, why := helper.Available(false); why != "" {
		t.Skip(why)
	}
}

type watcher struct {
	mu    sync.Mutex
	state proto.State
	img   *image.RGBA
	wake  chan struct{}
}

func newWatcher() *watcher { return &watcher{wake: make(chan struct{}, 1)} }

func (w *watcher) poke() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (w *watcher) onState(s proto.State) { w.mu.Lock(); w.state = s; w.mu.Unlock(); w.poke() }

func (w *watcher) onFrame(img *image.RGBA, _ image.Rectangle) {
	w.mu.Lock()
	if w.img == nil || w.img.Rect != img.Rect {
		w.img = image.NewRGBA(img.Rect)
	}
	copy(w.img.Pix, img.Pix)
	w.mu.Unlock()
	w.poke()
}

// until waits for cond, checked after each state or frame.
func (w *watcher) until(t *testing.T, what string, cond func(proto.State, *image.RGBA) bool) {
	t.Helper()
	deadline := time.After(30 * time.Second)
	for {
		w.mu.Lock()
		ok := cond(w.state, w.img)
		w.mu.Unlock()
		if ok {
			return
		}
		select {
		case <-w.wake:
		case <-deadline:
			w.mu.Lock()
			t.Fatalf("timed out waiting for %s (state %+v)", what, w.state)
		}
	}
}

func green(c color.RGBA) bool { return c.G > 200 && c.R < 40 && c.B < 40 }

// A page from a local server is loaded and painted in the sandboxed tab:
// the document comes through the parent's broker, the pixels through the
// shared memory, the title through the protocol.
func TestTabLoadsAndPaints(t *testing.T) {
	skipUnavailable(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(`<!doctype html><title>Hello tab</title><body style="margin:0;background:#00ff00"><p>hi</p>`))
	}))
	defer srv.Close()
	w := newWatcher()
	t0 := time.Now()
	tab, err := Start(Options{W: 320, H: 200, Loader: netload.NewLoader(), OnFrame: w.onFrame, OnState: w.onState, Stderr: os.Stderr})
	if err != nil {
		t.Fatal(err)
	}
	defer tab.Close()
	t.Logf("started in %v", time.Since(t0))
	if err := tab.Navigate(srv.URL + "/"); err != nil {
		t.Fatal(err)
	}
	w.until(t, "the title", func(s proto.State, _ *image.RGBA) bool { return s.Title == "Hello tab" })
	t.Logf("title after %v", time.Since(t0))
	w.until(t, "a green frame", func(_ proto.State, img *image.RGBA) bool {
		return img != nil && green(img.RGBAAt(300, 180))
	})
	t.Logf("green frame after %v", time.Since(t0))
	if err := tab.Err(); err != nil {
		t.Fatal(err)
	}
}

// The tab cannot fetch a URL the parent did not navigate it to: a
// top-level document needs the parent's token.
func TestTabNavigatesOnlyWithToken(t *testing.T) {
	skipUnavailable(t)
	var hitMu sync.Mutex
	var hits []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitMu.Lock()
		hits = append(hits, r.URL.Path)
		hitMu.Unlock()
		w.Write([]byte(`<title>ok</title>`))
	}))
	defer srv.Close()
	w := newWatcher()
	tab, err := Start(Options{W: 100, H: 100, Loader: netload.NewLoader(), OnFrame: w.onFrame, OnState: w.onState})
	if err != nil {
		t.Fatal(err)
	}
	defer tab.Close()
	// A navigation message whose token is for another URL.
	tok := tab.net.IssueNavToken(mustParse(t, srv.URL+"/allowed"))
	if err := tab.mux.Notify(proto.KNavigate, proto.Navigate{URL: srv.URL + "/other", Token: tok}.Encode()); err != nil {
		t.Fatal(err)
	}
	if err := tab.Navigate(srv.URL + "/allowed"); err != nil {
		t.Fatal(err)
	}
	w.until(t, "the allowed page", func(s proto.State, _ *image.RGBA) bool { return s.Title == "ok" })
	hitMu.Lock()
	defer hitMu.Unlock()
	for _, p := range hits {
		if p == "/other" {
			t.Fatal("the tab fetched a document with another URL's token")
		}
	}
}

// Killing the tab in the middle of a load ends it cleanly: the parent's
// fetch for it is cancelled and nothing hangs.
func TestTabKilledMidLoad(t *testing.T) {
	skipUnavailable(t)
	started, gone := make(chan struct{}), make(chan struct{})
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<title>slow</title>`))
		w.(http.Flusher).Flush()
		once.Do(func() { close(started) })
		<-r.Context().Done()
		close(gone)
	}))
	defer srv.Close()
	tab, err := Start(Options{W: 100, H: 100, Loader: netload.NewLoader()})
	if err != nil {
		t.Fatal(err)
	}
	defer tab.Close()
	tab.Navigate(srv.URL + "/")
	select {
	case <-started:
	case <-time.After(30 * time.Second):
		t.Fatal("the load did not start")
	}
	tab.Kill()
	select {
	case <-tab.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("tab not reaped")
	}
	select {
	case <-gone:
	case <-time.After(10 * time.Second):
		t.Fatal("the parent kept fetching for a dead tab")
	}
	if tab.Err() == nil {
		t.Fatal("no error for a killed tab")
	}
}

func mustParse(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// TestTabCost logs what one tab process costs after loading a small page
// (docs/tab-isolation.md: measure before fixing the process cap). It
// fails only if the tab does not load.
func TestTabCost(t *testing.T) {
	skipUnavailable(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(`<!doctype html><title>cost</title><style>body{font:16px sans-serif}</style><h1>Heading</h1><p>Some text in a paragraph.</p><script>document.title = "cost js"</script>`))
	}))
	defer srv.Close()
	w := newWatcher()
	t0 := time.Now()
	tab, err := Start(Options{W: 1280, H: 800, Scripting: true, Loader: netload.NewLoader(), OnFrame: w.onFrame, OnState: w.onState})
	if err != nil {
		t.Fatal(err)
	}
	defer tab.Close()
	started := time.Since(t0)
	tab.Navigate(srv.URL + "/")
	w.until(t, "the scripted title", func(s proto.State, img *image.RGBA) bool { return s.Title == "cost js" && img != nil })
	loaded := time.Since(t0)
	time.Sleep(500 * time.Millisecond) // let the first paints settle
	roll, _ := os.ReadFile(fmt.Sprintf("/proc/%d/smaps_rollup", tab.Pid()))
	field := func(name string) string {
		for _, line := range strings.Split(string(roll), "\n") {
			if strings.HasPrefix(line, name+":") {
				return strings.TrimSpace(strings.TrimPrefix(line, name+":"))
			}
		}
		return "?"
	}
	t.Logf("1280x800 tab: start %v, loaded+painted %v; Rss %s, Pss %s, Private_Dirty %s (shared frame memory counts when touched)",
		started.Round(time.Millisecond), loaded.Round(time.Millisecond), field("Rss"), field("Pss"), field("Private_Dirty"))
	// Hidden and trimmed, as a background tab.
	tab.SetVisible(false)
	tab.Trim(true)
	time.Sleep(time.Second)
	roll, _ = os.ReadFile(fmt.Sprintf("/proc/%d/smaps_rollup", tab.Pid()))
	t.Logf("hidden and trimmed: Rss %s, Pss %s, Private_Dirty %s", field("Rss"), field("Pss"), field("Private_Dirty"))
	// Shown again: it repaints.
	w.mu.Lock()
	w.img = nil
	w.mu.Unlock()
	tab.SetVisible(true)
	w.until(t, "a frame after showing", func(_ proto.State, img *image.RGBA) bool { return img != nil })
}

// A navigation the page starts (here a script) loads through the broker
// with the page's authority: the server sees the first page as referrer.
func TestTabPageNavigation(t *testing.T) {
	skipUnavailable(t)
	referer := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.URL.Path {
		case "/":
			w.Write([]byte(`<title>first</title><script>location.href = "/second"</script>`))
		case "/second":
			select {
			case referer <- r.Header.Get("Referer"):
			default:
			}
			w.Write([]byte(`<title>second</title>`))
		}
	}))
	defer srv.Close()
	w := newWatcher()
	tab, err := Start(Options{W: 200, H: 100, Scripting: true, Loader: netload.NewLoader(), OnFrame: w.onFrame, OnState: w.onState})
	if err != nil {
		t.Fatal(err)
	}
	defer tab.Close()
	tab.Navigate(srv.URL + "/")
	w.until(t, "the page's navigation", func(s proto.State, _ *image.RGBA) bool { return s.Title == "second" })
	if got := <-referer; got != srv.URL+"/" {
		t.Fatalf("referrer %q: the navigation did not carry the page's authority", got)
	}
}

// Close waits for a callback in progress and none runs after it.
func TestCloseWaitsForCallbacks(t *testing.T) {
	skipUnavailable(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`<title>x</title>`))
	}))
	defer srv.Close()
	entered, release := make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	inCallback, after := false, false
	var once sync.Once
	closed := make(chan struct{})
	tab, err := Start(Options{W: 100, H: 100, Loader: netload.NewLoader(), OnState: func(proto.State) {
		mu.Lock()
		inCallback = true
		select {
		case <-closed:
			after = true
		default:
		}
		mu.Unlock()
		once.Do(func() { close(entered); <-release })
		mu.Lock()
		inCallback = false
		mu.Unlock()
	}})
	if err != nil {
		t.Fatal(err)
	}
	tab.Navigate(srv.URL + "/")
	select {
	case <-entered:
	case <-time.After(30 * time.Second):
		t.Fatal("no state")
	}
	returned := make(chan struct{})
	go func() { tab.Close(); close(returned) }()
	select {
	case <-returned:
		t.Fatal("Close returned while OnState was running")
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	<-returned
	close(closed)
	mu.Lock()
	defer mu.Unlock()
	if inCallback || after {
		t.Fatal("a callback ran after Close")
	}
}
