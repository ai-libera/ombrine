package tab

import (
	"context"
	"image"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"runtime/debug"
	"runtime/pprof"
	"testing"
	"time"

	"browser/engine"
	"browser/netload"
)

// TestPageCostInProcess loads the page TestTabCost (tabproc/host) uses,
// with the tab's engine configuration, in this process and logs the Go
// heap it takes. TAB_HEAP_PROFILE=file also writes a heap profile.
func TestPageCostInProcess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(`<!doctype html><title>cost</title><style>body{font:16px sans-serif}</style><h1>Heading</h1><p>Some text in a paragraph.</p><script>document.title = "cost js"</script>`))
	}))
	defer srv.Close()
	stats := func() runtime.MemStats {
		runtime.GC()
		debug.FreeOSMemory()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m
	}
	before := stats()
	title := make(chan string, 16)
	p := engine.NewPage(engine.Config{Width: 1280, Height: 800, DPR: 1, Loader: netload.NewLoader(), ScriptingEnabled: true,
		OnTitle: func(s string) { title <- s }, OnConsole: func(string, string) {},
		// As the tab: frames are presented (the compositor keeps its
		// buffers) and read back.
		OnFrame: func(*image.RGBA, image.Rectangle) {}})
	defer p.Close()
	p.Navigate(srv.URL + "/")
	deadline := time.After(30 * time.Second)
	for got := ""; got != "cost js"; {
		select {
		case got = <-title:
		case <-deadline:
			t.Fatal("page did not load")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	p.WaitIdle(ctx)
	cancel()
	time.Sleep(300 * time.Millisecond)
	after := stats()
	mb := func(v uint64) float64 { return float64(v) / (1 << 20) }
	t.Logf("live heap %.1f MB -> %.1f MB (+%.1f); heap sys %.1f MB; stacks %.1f MB; other sys %.1f MB; total sys %.1f MB; goroutines %d",
		mb(before.HeapAlloc), mb(after.HeapAlloc), mb(after.HeapAlloc-before.HeapAlloc), mb(after.HeapSys), mb(after.StackSys), mb(after.OtherSys+after.GCSys+after.MSpanSys+after.MCacheSys+after.BuckHashSys), mb(after.Sys), runtime.NumGoroutine())
	if f := os.Getenv("TAB_HEAP_PROFILE"); f != "" {
		out, err := os.Create(f)
		if err != nil {
			t.Fatal(err)
		}
		pprof.Lookup("heap").WriteTo(out, 0)
		out.Close()
	}
}
