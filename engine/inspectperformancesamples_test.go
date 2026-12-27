package engine

import (
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"browser/js"
)

func TestInspectProfileSamples(t *testing.T) {
	t.Parallel()
	const code = `function leaf(n) {
  let total = 0;
  for (let i=0; i<n; ++i) {
    total += i % 5;
  }
  return total;
}
function middle(n) {
  return leaf(n);
}
function handleClick() {
  window.finished = middle(35000);
}
document.querySelector("button").addEventListener("click", handleClick);`
	srv := newServer(t, map[string]string{
		"/":        `<title>Sample</title><button>Start</button><script src="/work.js?private=1"></script>`,
		"/work.js": code,
	})
	target := newWebPage(t, func(c *Config) { c.Inspect = fakeInspectHost{} })
	target.load(srv.URL + "/")
	tab := &fakeInspect{page: target.Page}
	tp := newInspectPage(t, fakeInspectHost{"t": tab}, "tab=t&view=performance")
	waitText(t, tp, "sampled recording offered", "Record with JS samples")
	act := func(cmd string) { ipAct(tp, formWith("op", "profile"), nil, "cmd="+cmd) }
	act("sample")
	waitText(t, tp, "recording", "JS interpreter samples")
	target.Eval(`document.querySelector("button").click()`)
	waitText(t, tp, "sampled functions", "Select a function to see a sampled stack")
	act("stop")
	waitText(t, tp, "stopped", "Record now")
	if strings.Contains(docText(tp), "private=1") {
		t.Error("exposed script query in function table")
	}
	var row, frame string
	var recorded int
	tp.do(func(d *Doc) {
		st := d.ds.ipage.insp
		panel := st.samplePanel(st.snap)
		recorded = panel.Count
		if len(panel.Rows) < 3 || panel.Rows[0].Name != "leaf" || panel.Rows[0].Self == 0 || recorded >= inspectProfileLimit {
			t.Errorf("unexpected function summary: %+v", panel)
			return
		}
		row = strconv.Itoa(panel.Rows[0].Entry)
	})
	if row == "" {
		return
	}
	target.Eval(`document.querySelector("button").click()`)
	target.do(func(d *Doc) {
		r := d.ds.p.inspectProfiler.Load()
		if r == nil || !r.disarmed || r.timer != nil || len(r.samples) != recorded {
			t.Error("Stop left a sampler armed or continued recording")
		}
	})
	ipAct(tp, allOf(formWith("op", "profile"), formWith("cmd", "stack")), nil, "entry="+row)
	waitText(t, tp, "sample stack", "Sampled stack · active function first")
	tp.do(func(d *Doc) {
		st := d.ds.ipage.insp
		panel := st.samplePanel(st.snap)
		for _, site := range panel.Stack {
			if site.Name == "middle" && site.where.Line == 9 {
				frame = strconv.Itoa(site.Entry)
			}
		}
		if frame == "" {
			t.Errorf("missing active call site, expected line 9 inside middle: %+v", panel.Stack)
			return
		}
		view := url.Values{"view": {"performance"}}
		for _, bad := range []struct{ field, value string }{
			{"entry", "0"}, {"entry", "999999999999999999999"}, {"stack", "0"}, {"document", "old"}, {"recording", "old"},
		} {
			q := url.Values{"view": {"performance"}, "cmd": {"sampleframe"}, "entry": {frame}, "stack": {row},
				"document": {strconv.FormatUint(st.document, 10)}, "recording": {strconv.FormatUint(st.profile.id, 10)}}
			q.Set(bad.field, bad.value)
			st.profileAction(tab, q, view)
			if q.Get("view") != "performance" || st.source.id != 0 {
				t.Errorf("accepted stale or invalid %s", bad.field)
			}
		}
	})
	if frame == "" {
		return
	}
	ipAct(tp, allOf(formWith("op", "profile"), formWith("cmd", "sampleframe")), nil, "entry="+frame)
	tp.waitFor("jump to active call, not declaration", func(d *Doc) bool {
		v := d.ds.ipage.insp.source.view
		return v != nil && v.Line == 9
	})
	if u := tp.url(); !strings.Contains(u, "view=sources") || strings.Contains(u, "work.js") || strings.Contains(u, "entry=") || strings.Contains(u, "stack=") {
		t.Errorf("source view URL: %q", u)
	}
	if got := evalJS(target, "window.finished"); got != "70000" {
		t.Errorf("script result: %s", got)
	}
}

func TestInspectProfileSampleRanking(t *testing.T) {
	t.Parallel()
	id := [32]byte{1}
	sources := []inspectSource{{SourceID: id}}
	f := func(line int) js.DebugSampleFrame {
		return js.DebugSampleFrame{Name: "worker",
			Declaration: js.DebugLocation{SourceID: id, Line: line, Column: 1},
			Location:    js.DebugLocation{SourceID: id, Line: line + 1, Column: 2}}
	}
	a, b := f(1), f(5)
	rec := a
	rec.Location.Line++
	unknown := f(9)
	unknown.Declaration.SourceID = [32]byte{2}
	samples := []js.DebugSample{
		{Frames: []js.DebugSampleFrame{a, rec, b}, Truncated: true},
		{Frames: []js.DebugSampleFrame{b, a}},
		{Frames: []js.DebugSampleFrame{rec}},
		{Truncated: true},
		{Frames: []js.DebugSampleFrame{unknown, a}},
	}
	var d inspectSamplePanel
	groups := d.group(samples, sources)
	if !d.Clipped || d.Missing != 2 || len(groups) != 2 ||
		groups[0].self != 2 || groups[0].total != 3 || groups[0].sample != 0 ||
		groups[1].self != 1 || groups[1].total != 2 || groups[1].sample != 1 {
		t.Fatalf("ranking: %+v, missing %d, clipped %t", groups, d.Missing, d.Clipped)
	}
	for i := 0; i < 20; i++ {
		samples = append(samples, js.DebugSample{Frames: []js.DebugSampleFrame{f(100 + i)}})
	}
	if got := (&inspectSamplePanel{}).group(samples, sources); len(got) != 8 || got[0].sample != 0 || got[1].sample != 1 || got[2].sample != 5 {
		t.Fatalf("limit or stable ties: %+v", got)
	}
}

func TestInspectProfileSamplerLifetime(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<script>window.ready=true</script>`)
	var current *inspectProfile
	target.do(func(d *Doc) {
		p := d.ds.p
		newProfile := func() *inspectProfile {
			return &inspectProfile{page: p, gen: d.ds.gen, commit: p.AgentGeneration(), sampled: true}
		}
		cancelled := newProfile()
		cancelled.requestStop(true)
		cancelled.begin()
		if p.inspectProfiler.Load() != nil {
			t.Error("installed after detach")
		}
		old := newProfile()
		old.commit++
		old.begin()
		if p.inspectProfiler.Load() != nil {
			t.Error("installed in a different commit")
		}
		full := newProfile()
		full.begin()
		for i := 0; i < inspectProfileLimit; i++ {
			if keep := full.sample(js.DebugSample{Truncated: true}); keep != (i+1 < inspectProfileLimit) {
				t.Errorf("sampler returned %v at %d", keep, i+1)
				break
			}
		}
		if full.sample(js.DebugSample{}) || !full.stopped.Load() || !full.disarmed || len(full.samples) != inspectProfileLimit || full.timer != nil {
			t.Error("empty samples bypassed recording budget")
		}
		expired := newProfile()
		expired.begin()
		expired.start = time.Now().Add(-inspectProfileLifetime)
		if expired.sample(js.DebugSample{}) || len(expired.samples) > 0 || !expired.disarmed {
			t.Error("recorded after deadline")
		}
		expired.requestStop(true)
		current = newProfile()
		current.begin()
	})
	target.do(func(d *Doc) {
		if d.ds.p.inspectProfiler.Load() != current || current.disarmed {
			t.Error("an older queued stop disarmed a new sampler")
		}
		current.requestStop(false)
		if current.sample(js.DebugSample{}) || len(current.samples) > 0 {
			t.Error("sampled after stop while target was busy")
		}
	})
	target.do(func(d *Doc) {
		if !current.disarmed || current.timer != nil {
			t.Error("did not disarm on target loop")
		}
	})
}

func TestInspectProfileSamplerOwnership(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<script>window.ready=true</script>`)
	tab := &fakeInspect{page: target.Page}
	st := &inspectDoc{document: 1}
	defer st.clearProfile()
	target.do(func(d *Doc) { st.snap = inspectTake(d, "", false) })
	st.snap.Answered, st.snap.View = true, "performance"
	view := url.Values{"view": {"performance"}}
	act := func(cmd string, recording uint64) {
		q := url.Values{"cmd": {cmd}, "document": {"1"}, "recording": {strconv.FormatUint(recording, 10)}}
		st.profileAction(tab, q, view)
	}
	start := func(previous uint64) *inspectProfile {
		t.Helper()
		act("sample", previous)
		r := st.profile
		if r == nil || r.id == previous {
			t.Fatal("sampling did not start")
		}
		target.do(func(d *Doc) {
			if d.ds.p.inspectProfiler.Load() != r || r.disarmed {
				t.Error("runtime not armed for this recording")
			}
		})
		return r
	}
	target.do(func(d *Doc) {
		// Hold the target loop until the tab has lost this Page.
		act("sample", 0)
		tab.mu.Lock()
		tab.page = nil
		tab.mu.Unlock()
	})
	target.do(func(d *Doc) {
		if st.profile == nil || !st.profile.stopped.Load() || d.ds.p.inspectProfiler.Load() != nil {
			t.Error("queued action installed a sampler on a detached page")
		}
		tab.mu.Lock()
		tab.page = target.Page
		tab.mu.Unlock()
	})
	st.clearProfile()
	old := start(0)
	st.snap.Answered, st.snap.Profiling = false, false
	act("record", old.id)
	if st.profile != old || !st.inspectPerformance(st.snap).Active {
		t.Error("busy refresh replaced or hid the current recording")
	}
	act("stop", old.id)
	if !old.stopped.Load() {
		t.Error("busy stop did not act immediately")
	}
	target.do(func(d *Doc) {
		if !old.disarmed || d.ds.p.inspectProfiler.Load() != old {
			t.Error("stop must disarm and preserve collected samples")
		}
	})
	st.snap.Answered = true
	next := start(old.id)
	act("clear", old.id)
	if st.profile != next || next.stopped.Load() {
		t.Error("stale clear stopped a new recording")
	}
	st.clearProfile() // inspector detached
	target.do(func(d *Doc) {
		if !next.disarmed || d.ds.p.inspectProfiler.Load() != nil {
			t.Error("detaching left the sampling hook installed")
		}
	})
	leaving := start(0)
	target.load("data:text/html,<title>changed</title>")
	target.do(func(d *Doc) {
		if !leaving.stopped.Load() || !leaving.disarmed || d.ds.p.inspectProfiler.Load() != nil {
			t.Error("navigation left the sampling hook installed")
		}
	})
	act("sample", leaving.id)
	if st.profile != leaving {
		t.Error("replacement document accepted an old Record action")
	}
}
