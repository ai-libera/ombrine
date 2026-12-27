package engine

import (
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"browser/js"
)

func TestInspectProfileSource(t *testing.T) {
	t.Parallel()
	const code = `"use strict";

function press() {
  window.presses = (window.presses || 0) + 1;
}
document.querySelector("button").addEventListener("click", press);`
	srv := newServer(t, map[string]string{
		"/":          `<title>Callbacks</title><button>Press</button><script src="/events.js?x=private"></script>`,
		"/events.js": code,
	})
	target := newWebPage(t, func(c *Config) { c.Inspect = fakeInspectHost{} })
	target.load(srv.URL + "/")
	tab := &fakeInspect{page: target.Page}
	tp := newInspectPage(t, fakeInspectHost{"t": tab}, "tab=t&view=performance")
	waitText(t, tp, "profiler", "Callbacks")
	act := func(cmd string) { ipAct(tp, formWith("op", "profile"), nil, "cmd="+cmd) }
	act("record")
	waitText(t, tp, "recording", "Stop")
	target.Eval(`document.querySelector("button").click(); document.querySelector("button").click()`)
	waitText(t, tp, "registered callback", "events.js:3:1")
	waitText(t, tp, "callback summary", "Top JavaScript callbacks")
	act("stop")
	waitText(t, tp, "recording stopped", "Record now")
	if strings.Contains(docText(tp), "x=private") {
		t.Error("profile label exposed a query string")
	}
	var row string
	tp.do(func(d *Doc) {
		st := d.ds.ipage.insp
		if st.snap.Sampled || len(st.snap.Samples) != 0 || st.profile.sampled {
			t.Error("ordinary recording enabled sampling")
		}
		want := js.DebugSourceID(srv.URL+"/events.js?x=private", code)
		for i, span := range st.snap.Spans {
			if span.name == "JavaScript · press" && span.location == (js.DebugLocation{SourceID: want, Line: 3, Column: 1}) {
				row = strconv.Itoa(i + 1)
				break
			}
		}
		callbacks := st.inspectPerformance(st.snap).Callbacks
		if len(callbacks) != 1 || callbacks[0].Name != "press" || callbacks[0].Calls != 2 || strconv.Itoa(callbacks[0].Index) != row {
			t.Errorf("unexpected summary: %+v", callbacks)
		}
		if row == "" {
			t.Errorf("missing click handler location in %d entries", len(st.snap.Spans))
			return
		}
		view := url.Values{"view": {"performance"}}
		for _, bad := range []struct{ field, value string }{
			{"entry", "0"}, {"entry", "9999999999999999999999"}, {"document", "old"}, {"recording", "old"},
		} {
			q := url.Values{
				"view": {"performance"}, "cmd": {"source"}, "entry": {row},
				"document": {strconv.FormatUint(st.document, 10)}, "recording": {strconv.FormatUint(st.profile.id, 10)},
			}
			q.Set(bad.field, bad.value)
			st.profileAction(tab, q, view)
			if q.Get("view") != "performance" || st.source.id != 0 {
				t.Errorf("accepted stale or invalid %s", bad.field)
			}
		}
	})
	if row == "" {
		return
	}
	ipAct(tp, allOf(formWith("op", "profile"), formWith("cmd", "source")), nil, "entry="+row)
	tp.waitFor("selected callback declaration", func(d *Doc) bool {
		view := d.ds.ipage.insp.source.view
		return view != nil && view.Line == 3
	})
	if u := tp.url(); !strings.Contains(u, "view=sources") || strings.Contains(u, "events.js") || strings.Contains(u, "entry=") || strings.Contains(u, "recording=") {
		t.Errorf("source view URL: %q", u)
	}
	if got := evalJS(target, "window.presses"); got != "2" {
		t.Errorf("handler ran %s times", got)
	}
	if requests := strings.Join(srv.requests(), "\n"); strings.Count(requests, "GET /events.js") != 1 {
		t.Errorf("inspection repeated requests: %s", requests)
	}
}

func TestInspectProfileTopCallbacks(t *testing.T) {
	t.Parallel()
	var spans []inspectSpan
	var phases []inspectPhase
	add := func(name, label string, id byte, col, ms int) {
		loc := js.DebugLocation{SourceID: [32]byte{id}, Line: 8, Column: col}
		spans = append(spans, inspectSpan{name: name, location: loc, duration: time.Duration(ms) * time.Millisecond})
		phases = append(phases, inspectPhase{Location: label, Index: len(spans)})
	}
	longName := strings.Repeat("样", 46) + "Handler"
	longFile := strings.Repeat("é", 58) + ".js:8:12"
	add("dispatch", "", 0, 0, 500)
	add("JavaScript · hidden", "", 1, 1, 700)
	add("JavaScript · unknown", "x.js:8:1", 0, 1, 800)
	add("JavaScript · "+longName, longFile, 1, 12, 8)
	// Identical labels must not merge distinct scripts or columns.
	add("JavaScript · other", longFile, 2, 12, 13)
	add("JavaScript · neighbor", longFile, 1, 14, 13)
	add("JavaScript · "+longName, longFile, 1, 12, 11)
	for i := 1; i <= 9; i++ {
		add("JavaScript · small", "other.js:8:1", byte(i+2), 1, i)
	}
	got := inspectTopCallbacks(spans, phases)
	if len(got) != 8 || got[0].Total != "19.00 ms" || got[0].Calls != 2 || got[0].Index != 4 || got[7].Total != "5.00 ms" {
		t.Fatalf("ranking: %+v", got)
	}
	if got[1].Name != "other" || got[2].Name != "neighbor" || got[1].Index != 5 || got[2].Index != 6 {
		t.Fatalf("merged or reordered different positions: %+v", got)
	}
	if !strings.HasSuffix(got[0].Name, "Handler") || !strings.HasSuffix(got[0].Location, ".js:8:12") ||
		!utf8.ValidString(got[0].Title) || !strings.Contains(got[0].Title, longName+" "+longFile) ||
		utf8.RuneCountInString(got[0].Name) > 40 || utf8.RuneCountInString(got[0].Location) > 40 {
		t.Errorf("abbreviated callback: %+v", got[0])
	}
}
