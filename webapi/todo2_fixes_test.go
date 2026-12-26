package webapi_test

import (
	"sync"
	"testing"
	"time"

	"browser/webapi"
	"browser/webapi/webapitest"
)

// mutableNavTimingHost simulates engine/streamparse.go updating
// Fetch.ResponseEnd (and sizes) after NewWindow has already run.
type mutableNavTimingHost struct {
	*webapitest.Host
	mu sync.Mutex
	nt webapi.NavigationTiming
}

func (h *mutableNavTimingHost) NavigationTiming() (webapi.NavigationTiming, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.nt, true
}

func TestStreamedNavigationTimingResponseEnd(t *testing.T) {
	e := newEnv(t, ``)
	origin := e.Clock.Add(-500 * time.Millisecond)
	ms := func(d int) time.Time { return origin.Add(time.Duration(d) * time.Millisecond) }

	// Case 1: responseEnd starts at header time (40 ms), then the streamed
	// body finishes at 120 ms with final sizes.
	h := &mutableNavTimingHost{
		Host: e.Host,
		nt: webapi.NavigationTiming{
			Type:  "navigate",
			Start: origin,
			Fetch: webapi.ResourceTiming{
				StartTime:      ms(10),
				FetchStart:     ms(10),
				RequestStart:   ms(20),
				ResponseStart:  ms(40),
				ResponseEnd:    ms(40),
				ResponseStatus: 200,
				ContentType:    "text/html",
			},
		},
	}
	w := webapi.NewWindow(h, webapi.Options{})
	defer w.Close()

	ev := func(src string) string {
		t.Helper()
		v, err := w.Eval(src)
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		s, _ := w.Runtime().ToString(v)
		return s
	}
	if got := ev(`performance.getEntriesByType('navigation')[0].responseEnd`); got != "40" {
		t.Fatalf("initial responseEnd = %q, want 40", got)
	}

	// Stream finishes at 120 ms.
	h.mu.Lock()
	h.nt.Fetch.ResponseEnd = ms(120)
	h.nt.Fetch.TransferSize = 2300
	h.nt.Fetch.EncodedBodySize = 2000
	h.nt.Fetch.DecodedBodySize = 4096
	h.mu.Unlock()

	checks := [][2]string{
		{`performance.getEntriesByType('navigation')[0].responseEnd`, "120"},
		{`performance.getEntriesByType('navigation')[0].toJSON().responseEnd`, "120"},
		{`(() => { const n = performance.getEntriesByType('navigation')[0]; return [n.responseStart, n.responseEnd, n.transferSize, n.encodedBodySize, n.decodedBodySize].join(); })()`, "40,120,2300,2000,4096"},
		{`performance.timing.responseEnd - performance.timing.navigationStart`, "120"},
		{`performance.timing.toJSON().responseEnd - performance.timing.navigationStart`, "120"},
		{`performance.measure('body', 'responseStart', 'responseEnd').duration`, "80"},
	}
	for _, tc := range checks {
		if got := ev(tc[0]); got != tc[1] {
			t.Errorf("%s:\n got %q\nwant %q", tc[0], got, tc[1])
		}
	}

	// Case 2: responseEnd initially zero while responseStart is set (40 ms).
	// responseStart must not be clamped down to startTime, and a later update
	// observed through NavigationTimingHost sets responseEnd cleanly.
	e2 := newEnv(t, ``)
	h2 := &mutableNavTimingHost{
		Host: e2.Host,
		nt: webapi.NavigationTiming{
			Type:  "navigate",
			Start: origin,
			Fetch: webapi.ResourceTiming{
				StartTime:      ms(10),
				FetchStart:     ms(10),
				RequestStart:   ms(20),
				ResponseStart:  ms(40),
				ResponseStatus: 200,
			},
		},
	}
	w2 := webapi.NewWindow(h2, webapi.Options{})
	defer w2.Close()
	ev2 := func(src string) string {
		t.Helper()
		v, err := w2.Eval(src)
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		s, _ := w2.Runtime().ToString(v)
		return s
	}
	if got := ev2(`performance.getEntriesByType('navigation')[0].responseStart`); got != "40" {
		t.Errorf("zero-responseEnd responseStart = %q, want 40", got)
	}
	h2.mu.Lock()
	h2.nt.Fetch.ResponseEnd = ms(95)
	h2.mu.Unlock()
	if got := ev2(`performance.getEntriesByType('navigation')[0].responseEnd`); got != "95" {
		t.Errorf("updated zero-responseEnd = %q, want 95", got)
	}
}

