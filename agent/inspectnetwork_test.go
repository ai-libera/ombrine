package agent

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"browser/engine"
	"browser/netload"
)

type networkTestHost struct{}

func (networkTestHost) InspectTab(string) engine.InspectTarget { return nil }

// Exercise the normal loader, including window.fetch's separate context,
// its live stream and the original navigation. The inspector must not
// change what the recorder returns to its existing API consumers.
func TestInspectResponseCapture(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Content-Type", "text/plain")
		io.WriteString(w, "elsewhere")
	}))
	defer other.Close()
	prefix := "begin " + strings.Repeat("x", maxBodyBytes)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, `<title>Recorded</title><script>
				fetch("/data").then(r => r.text());
				fetch("/big").then(r => r.text());
				fetch("%s/remote").then(r => r.text());
			</script>`, other.URL)
		case "/data":
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"ready":true}`)
		case "/big":
			w.Header().Set("Content-Type", "text/plain")
			io.WriteString(w, prefix)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	l := netload.NewLoader()
	WrapLoader(l)
	p := engine.NewPage(engine.Config{Width: 360, Height: 240, Loader: l, ScriptingEnabled: true, Inspect: networkTestHost{}})
	defer p.Close()
	r := NewRecorder()
	r.Attach(p)
	defer r.Detach()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	p.Navigate(srv.URL + "/")
	if err := p.WaitIdle(ctx); err != nil {
		t.Fatal(err)
	}
	ready := func() map[string]*NetEntry {
		m := make(map[string]*NetEntry)
		for _, e := range r.Network() {
			if e.Done && !e.streaming && !e.settling {
				m[e.URL] = e
			}
		}
		return m
	}
	var entries map[string]*NetEntry
	for ctx.Err() == nil {
		entries = ready()
		if entries[srv.URL+"/"] != nil && entries[srv.URL+"/data"] != nil && entries[srv.URL+"/big"] != nil && entries[other.URL+"/remote"] != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	for _, suffix := range []string{"/", "/data", "/big"} {
		e := entries[srv.URL+suffix]
		if e == nil {
			t.Fatalf("missing %s; %d finished requests", suffix, len(entries))
		}
		if e.source == (engine.InspectResponseSource{}) || e.Err != "" || e.timing == nil || e.timing.FirstByte < e.timing.Request || e.timing.FirstByte > e.Duration {
			t.Errorf("%s: wrong source or phases (zero=%v, error=%q, timing=%+v, duration=%v)", suffix, e.source == (engine.InspectResponseSource{}), e.Err, e.timing, e.Duration)
		}
		if _, ok := (inspectTarget{r}).InspectResponse(e.ID, engine.InspectNetworkScope{}); ok {
			t.Error("empty inspection scope granted access")
		}
	}
	if e := entries[other.URL+"/remote"]; e == nil || e.source != (engine.InspectResponseSource{}) || e.timing != nil || len(e.preview) > 0 {
		t.Error("cross-origin response marked as available")
	}
	if _, b, ok := r.NetEntry(entries[srv.URL+"/data"].ID); !ok || string(b) != `{"ready":true}` {
		t.Fatalf("ordinary recorder body = %q", b)
	}
	id := entries[srv.URL+"/big"].ID
	e, b, ok := r.NetEntry(id)
	if !ok || b != nil || len(e.preview) != maxPreviewBytes || string(e.preview) != prefix[:maxPreviewBytes] || e.Size != int64(len(prefix)) {
		t.Fatalf("oversized body retained %d normal bytes, %d preview bytes, total %d", len(b), len(e.preview), e.Size)
	}
	registry.RLock()
	old := registry.pages[p]
	registry.RUnlock()
	r.Detach()
	late := &NetEntry{source: e.source, preview: e.preview, timing: e.timing}
	r.addNet(late)
	r.Attach(p)
	// A fetch paused just after lookup didn't have a row for Detach
	// to revoke. Its completion still belongs to the old attachment.
	pending := &NetEntry{}
	r.addNet(pending)
	r.finishNet(pending, func(entry *NetEntry) {
		old.setInspection(entry, e.source, e.timing)
		entry.keepPreview(e.preview)
	})
	for _, row := range []int64{id, late.ID, pending.ID} {
		if e, _, ok := r.NetEntry(row); !ok || e.source != (engine.InspectResponseSource{}) || e.preview != nil || e.timing != nil {
			t.Fatal("reattachment inherited inspection data")
		}
	}
	for range maxBodyEntries {
		r.addNet(&NetEntry{})
	}
	if e, _, ok := r.NetEntry(id); !ok || !e.bodyExpired || e.preview != nil {
		t.Fatal("preview was not evicted")
	}
}

func TestInspectResponseEviction(t *testing.T) {
	r := NewRecorder()
	start := func() (*NetEntry, func([]byte, error)) {
		e := &NetEntry{Start: time.Now(), MIME: "text/plain"}
		r.addNet(e)
		resp := &netload.Response{ContentType: e.MIME}
		streamEntries.Store(resp, streamEntry{r, e})
		r.finishNet(e, func(e *NetEntry) { e.settling = true })
		return e, netObserver{}.ObserveStream(resp, true)
	}
	e, tap := start()
	tap([]byte("partial"), nil)
	for range maxBodyEntries {
		r.addNet(&NetEntry{})
	}
	tap([]byte("ended"), nil)
	tap(nil, io.EOF)
	if c, b, ok := r.NetEntry(e.ID); !ok || b != nil || !c.bodyExpired || c.streaming || c.Size != 12 {
		t.Error("late stream resurrected an evicted body or lost its counter")
	}
	e, tap = start()
	tap([]byte("partial"), nil)
	r.ClearNetwork()
	tap([]byte("later"), nil)
	tap(nil, io.EOF)
	if _, _, ok := r.NetEntry(e.ID); ok || e.body != nil || e.preview != nil {
		t.Error("late stream retained a cleared body")
	}
}
