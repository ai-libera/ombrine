package engine

import (
	"cmp"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"browser/js"
)

// A row number may be reused by the next recording in the same document.
var inspectProfileID atomic.Uint64

const (
	inspectProfileLimit    = 512
	inspectProfileLifetime = time.Minute
)

// Only the target loop writes spans. An inspector can stop even if
// that loop is busy. Keep neither event payloads nor script objects.
type inspectProfile struct {
	page     *Page
	gen      uint64
	id       uint64
	commit   uint64
	sampled  bool
	stopped  atomic.Bool
	selected int // inspector loop only, representative stack button

	// Target loop only. No script values, runtime or script source.
	start    time.Time
	timer    *time.Timer
	disarmed bool
	spans    []inspectSpan
	samples  []js.DebugSample
	depth    int
}

// Called before the outgoing document's lifecycle events and before its
// runtime can enter the back/forward cache. Runs on the target loop.
func (p *Page) leaveInspectProfile() {
	if r := p.inspectProfiler.Load(); r != nil {
		r.disarm(true)
	}
}

// Only the target loop installs and removes runtime hooks. An old Stop
// or Clear task must never disarm another inspector's newer recording.
func (r *inspectProfile) disarm(retire bool) {
	r.stopped.Store(true)
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
	p := r.page
	if p.inspectProfiler.Load() != r {
		return
	}
	if !r.disarmed && p.cur != nil && p.cur.gen == r.gen {
		if rt := scriptRuntime(p.cur); rt != nil {
			rt.SetEntryProfiler(nil)
			if r.sampled {
				rt.SetStackSampler(nil)
			}
		}
		r.disarmed = true
	}
	if retire {
		p.inspectProfiler.Store(nil)
	}
}

// Stop immediately, including when a long script is keeping the target
// loop busy. A page-level task also disarms an idle runtime. Unlike a
// document task it cannot be held for a later back/forward restoration.
func (r *inspectProfile) requestStop(retire bool) {
	r.stopped.Store(true)
	r.page.post("internal-page", func() { r.disarm(retire) })
}

func (r *inspectProfile) current() bool {
	p := r.page
	return !p.closing.Load() && p.cur != nil && p.cur.gen == r.gen && !p.cur.unloaded &&
		p.running.Load() == p.cur && p.AgentGeneration() == r.commit
}

func (r *inspectProfile) begin() {
	p := r.page
	if r.stopped.Load() || !r.current() || agentInternal(p.cur) {
		r.stopped.Store(true)
		return
	}
	rt := scriptRuntime(p.cur)
	if r.sampled && rt == nil {
		r.stopped.Store(true)
		return
	}
	p.leaveInspectProfile()
	r.start = time.Now()
	p.inspectProfiler.Store(r)
	if rt != nil {
		rt.SetEntryProfiler(p.inspectEntry)
		if r.sampled {
			rt.SetStackSampler(r.sample)
		}
	}
	r.timer = time.AfterFunc(inspectProfileLifetime, func() { r.requestStop(false) })
	if r.stopped.Load() {
		r.disarm(true)
	}
}

func (r *inspectProfile) accepting() bool {
	if r.stopped.Load() || !r.current() || len(r.spans) >= inspectProfileLimit ||
		len(r.samples) >= inspectProfileLimit || time.Since(r.start) >= inspectProfileLifetime {
		r.disarm(false)
		return false
	}
	return true
}

func (r *inspectProfile) sample(v js.DebugSample) bool {
	if !r.sampled || r.page.inspectProfiler.Load() != r || !r.accepting() {
		return false
	}
	// Each VM sample owns its short copied names and detached frame slice.
	// Empty samples consume budget too, including unregistered scripts.
	r.samples = append(r.samples, v)
	if len(r.samples) >= inspectProfileLimit || r.stopped.Load() {
		r.disarm(false)
		return false
	}
	return true
}

type inspectSpan struct {
	name         string
	at, duration time.Duration
	depth        int
	location     js.DebugLocation
}

func (p *Page) inspectSpan(name string) func() {
	r := p.inspectProfiler.Load()
	if r == nil || r.stopped.Load() {
		return nil
	}
	// Only loop phases. Worker decode/raster spans have separate clocks.
	switch name {
	case "JavaScript", "render", "style", "restyle", "layout", "paint", "rendering observers", "script", "timers", "parser", "animation frame":
	default:
		if !strings.HasPrefix(name, "dispatch ") {
			return nil
		}
		name = "dispatch"
	}
	if !r.accepting() {
		return nil
	}
	i := len(r.spans)
	start := time.Now()
	r.spans = append(r.spans, inspectSpan{name: name, at: start.Sub(r.start), depth: r.depth})
	r.depth++
	return func() {
		r.depth--
		r.spans[i].duration = time.Since(start)
	}
}

// Attribute native-to-JavaScript entries (including callback work) to
// the script function. Copy only a bounded name and registered location.
func (p *Page) inspectEntry(name string) func() {
	r := p.inspectProfiler.Load()
	if r == nil || r.stopped.Load() {
		return nil
	}
	end := p.inspectSpan("JavaScript")
	if end != nil {
		span := &r.spans[len(r.spans)-1]
		if name != "" {
			span.name += " · " + strings.Clone(inspectText(name, 96))
		}
		if rt := scriptRuntime(p.cur); rt != nil {
			span.location = rt.DebugEntry()
		}
	}
	return end
}

func (st *inspectDoc) clearProfile() {
	if r := st.profile; r != nil {
		r.requestStop(true)
		st.profile = nil
	}
	st.snap.Spans = nil
	st.snap.Samples = nil
	st.snap.Sampled = false
	st.snap.Profiling = false
}

func (st *inspectDoc) profileAction(tgt InspectTarget, q, view url.Values) {
	if st == nil || st.snap.Internal || tgt == nil || st.snap.page != tgt.Page() ||
		!st.snap.currentDocument() || inspectViewName(view) != "performance" || q.Get("document") != strconv.FormatUint(st.document, 10) {
		return
	}
	cmd := lastValue(q["cmd"])
	if !st.snap.Answered && cmd != "stop" && cmd != "clear" {
		return
	}
	if r := st.profile; r != nil {
		if r.page != st.snap.page || r.gen != st.snap.gen || r.commit != r.page.AgentGeneration() {
			st.clearProfile()
			return // a fresh view can start another recording
		}
		if q.Get("recording") != strconv.FormatUint(r.id, 10) {
			return
		}
	} else if q.Get("recording") != "0" {
		return
	}
	switch cmd {
	case "stack", "sampleframe":
		st.sampleAction(q, cmd)
	case "source":
		// Trust only the displayed row of this recording. In particular,
		// no script ID, filename, line or column comes from the form.
		index, err := strconv.Atoi(q.Get("entry"))
		if err != nil || index < 1 || index > len(st.snap.Spans) || !st.profileLinks(st.snap) {
			return
		}
		loc := st.snap.Spans[index-1].location
		if loc.Column > 0 && st.openSource(loc.SourceID, loc.Line, loc.Column) {
			q.Set("view", "sources")
		}
	case "clear":
		st.clearProfile()
	case "stop":
		if st.profile != nil {
			st.profile.requestStop(false)
			st.snap.Profiling = false
		}
	case "record", "sample":
		if cmd == "sample" && !st.snap.Scripting {
			return
		}
		tp := st.snap.page
		st.clearProfile()
		r := &inspectProfile{page: tp, gen: st.snap.gen, id: inspectProfileID.Add(1), commit: st.snap.commit, sampled: cmd == "sample"}
		if tp.post("internal-page", func() {
			// A tab can outlive or replace its Page while the old loop is busy.
			if tgt.Page() != tp {
				r.stopped.Store(true)
				return
			}
			r.begin()
		}) {
			st.profile = r
			st.snap.Profiling, st.snap.Sampled = true, r.sampled
		}
	}
}

func (r *inspectProfile) snapshot(s *inspectSnap) {
	if r == nil || r.page != s.page || r.gen != s.gen || r.commit != s.commit || s.Internal || r.page.inspectProfiler.Load() != r {
		return
	}
	s.Profiling = r.accepting()
	s.Sampled = r.sampled
	s.Samples = slices.Clone(r.samples)
	s.Spans = append([]inspectSpan(nil), r.spans...)
}

type inspectPhase struct {
	Name, At, Duration, Left, Width string
	Depth                           int
	Slow                            bool
	Index                           int
	Location                        string
}
type inspectPerformanceData struct {
	Recording          uint64
	Samples            *inspectSamplePanel
	Callbacks          []inspectCallback
	Tracks             [][]inspectPhase
	Paints, SlowFrames int
	Active             bool
	Phases             []inspectPhase
	Totals             []inspectKV
}

type inspectCallback struct {
	Name, Location, Title, Total string
	Index, Calls                 int
	duration                     time.Duration
}

// Keep the first event as the jump target. A display label may be
// abbreviated, or shared by different scripts or authored mappings.
// Only an exact registered function position can combine callbacks.
func inspectTopCallbacks(spans []inspectSpan, phases []inspectPhase) []inspectCallback {
	byPosition := make(map[js.DebugLocation]int)
	var rows []inspectCallback
	for i, span := range spans {
		phase, loc := phases[i], span.location
		if phase.Location == "" || loc.SourceID == ([32]byte{}) || loc.Line < 1 || loc.Column < 1 {
			continue
		}
		kind, name, _ := strings.Cut(span.name, " · ")
		if kind != "JavaScript" {
			continue
		}
		index, ok := byPosition[loc]
		if !ok {
			index = len(rows)
			byPosition[loc] = index
			rows = append(rows, inspectCallback{Name: name, Location: phase.Location, Index: phase.Index})
		}
		rows[index].Calls++
		rows[index].duration += span.duration
	}
	// Equal totals retain recording order, including across live refreshes.
	slices.SortStableFunc(rows, func(a, b inspectCallback) int { return cmp.Compare(b.duration, a.duration) })
	rows = rows[:min(8, len(rows))]
	for i := range rows {
		r := &rows[i]
		r.Title = strings.TrimSpace(r.Name + " " + r.Location)
		r.Name, r.Location = shortProfileLabel(r.Name), shortProfileLabel(r.Location)
		r.Total = inspectProfileTime(r.duration)
	}
	return rows
}

func shortProfileLabel(s string) string {
	r := []rune(s)
	if len(r) <= 40 {
		return s
	}
	// Preserve the line and column and the end of long function names.
	return string(r[:23]) + "…" + string(r[len(r)-16:])
}

func inspectProfileTime(t time.Duration) string {
	return fmt.Sprintf("%.2f ms", float64(t)/float64(time.Millisecond))
}

func (st *inspectDoc) profileLinks(s inspectSnap) bool {
	return st != nil && st.profile != nil && s.Answered && !s.Internal && s.Scripting && s.SourcesReady &&
		s.View == "performance" && s.currentDocument() && st.profile.page == s.page && st.profile.gen == s.gen &&
		s.page.inspectProfiler.Load() == st.profile && st.profile.commit == s.page.AgentGeneration()
}

func (st *inspectDoc) inspectPerformance(s inspectSnap) inspectPerformanceData {
	d := inspectPerformanceData{Active: s.Profiling}
	if st != nil && st.profile != nil && st.profile.page == s.page && st.profile.gen == s.gen && st.profile.commit == s.commit {
		d.Recording = st.profile.id
		// Stop must remain available while the target is busy, even if an
		// in-flight refresh reports its pre-recording state.
		d.Active = !st.profile.stopped.Load()
		if st.profile.sampled {
			d.Samples = st.samplePanel(s)
		}
	}
	if len(s.Spans) == 0 {
		return d
	}
	start := s.Spans[0].at
	span := time.Nanosecond
	var order []string
	totals := map[string]time.Duration{}
	for _, v := range s.Spans {
		span = max(span, v.at+v.duration-start)
		k, _, _ := strings.Cut(v.name, " · ")
		if k == "paint" {
			d.Paints++
		}
		if k == "render" && v.duration >= frameInterval {
			d.SlowFrames++
		}
		if _, ok := totals[k]; !ok {
			order = append(order, k)
		}
		totals[k] += v.duration
	}
	ms := inspectProfileTime
	pct := func(t time.Duration) string { return strconv.FormatFloat(100*float64(t)/float64(span), 'f', 3, 64) }
	for _, k := range order {
		d.Totals = append(d.Totals, inspectKV{k, ms(totals[k])})
	}
	links := st.profileLinks(s)
	for i, v := range s.Spans {
		row := inspectPhase{
			Name: v.name, At: ms(v.at - start), Duration: ms(v.duration),
			Left: pct(v.at - start), Width: pct(v.duration), Depth: min(12, v.depth), Slow: v.duration >= 16*time.Millisecond,
		}
		if links && v.location.Line > 0 {
			row.Index, row.Location = i+1, st.locationLabel(v.location)
		}
		d.Phases = append(d.Phases, row)
		if v.depth < 12 {
			for len(d.Tracks) <= v.depth {
				d.Tracks = append(d.Tracks, nil)
			}
			d.Tracks[v.depth] = append(d.Tracks[v.depth], d.Phases[len(d.Phases)-1])
		}
	}
	if links {
		d.Callbacks = inspectTopCallbacks(s.Spans, d.Phases)
	}
	return d
}

const inspectPerformanceHTML = `
{{if eq .View "performance"}}<section id="performance">
<form class="bar" method="post" action="about:inspect"><input type="hidden" name="op" value="profile"><input type="hidden" name="document" value="{{.Document}}"><input type="hidden" name="recording" value="{{.Performance.Recording}}">
{{with .Performance}}{{if .Active}}<button name="cmd" value="stop" type="submit">{{T "inspectpage.stop" "Stop"}}</button>{{else}}<button name="cmd" value="record" type="submit">{{T "inspectpage.record" "Record now"}}</button>
{{if $.JS}}<button name="cmd" value="sample" type="submit">{{T "inspectsamples.record" "Record with JS samples"}}</button>{{end}}{{end}}
<button name="cmd" value="clear" type="submit">{{T "inspectpage.clear" "Clear"}}</button>
<span class="note">{{if .Samples}}{{T "inspectsamples.cap" "Up to 512 samples, 512 events or 60 seconds. Parent times include nested work."}}{{else}}{{T "inspectpage.profile_hint" "Up to 512 events or 60 seconds. Parent times include nested work."}}{{end}}</span></form>
` + inspectSampleHTML + `
{{if .Phases}}<div class="bar"><strong>{{T "inspectpage.render_stats" "{n} paints · {slow} rendering steps ≥ 16 ms" "n" .Paints "slow" .SlowFrames}}</strong>{{range .Totals}}<span>{{.K}} <strong>{{.V}}</strong></span>{{end}}</div>
<form action="about:inspect" method="post">
<input type="hidden" name="op" value="profile"><input type="hidden" name="cmd" value="source"><input type="hidden" name="document" value="{{$.Document}}"><input type="hidden" name="recording" value="{{.Recording}}">
{{if .Callbacks}}
<table class="net" style="max-width:760px;margin:6px 0 10px">
<thead><tr><th>{{T "inspectperformance.top" "Top JavaScript callbacks"}}</th><th class="num" style="width:1%">{{T "inspectperformance.calls" "Calls"}}</th><th class="num" style="width:1%">{{T "inspectperformance.total" "Total time"}}</th></tr></thead>
<tbody>{{range .Callbacks}}<tr><td style="word-break:break-all" title="{{.Title}}"><strong>{{if .Name}}{{.Name}}{{else}}{{T "inspectpage.anonymous" "anonymous"}}{{end}}</strong>
<button type="submit" class="link callback" style="max-width:100%;word-break:break-all;white-space:normal" name="entry" value="{{.Index}}" title="{{.Title}}">{{.Location}}</button></td><td class="num">{{.Calls}}</td><td class="num">{{.Total}}</td></tr>{{end}}</tbody>
</table>{{end}}
<div class="timeline" aria-hidden="true">{{range .Tracks}}<div class="lane">{{range .}}<span{{if .Slow}} class="slow"{{end}} style="left:{{.Left}}%;width:{{.Width}}%" title="{{.Name}} · {{.At}} · {{.Duration}}">{{.Name}}</span>{{end}}</div>{{end}}</div>
<table class="net"><thead><tr><th>{{T "inspectpage.k_type" "Type"}}</th><th>{{T "inspectpage.start" "Start"}}</th><th>{{T "inspectpage.k_time" "Time"}}</th><th style="width:42%">{{T "inspectpage.waterfall" "Waterfall"}}</th></tr></thead>
<tbody>{{range .Phases}}<tr{{if .Slow}} class="failed"{{end}}><td style="padding-left:{{.Depth}}em;word-break:break-all">{{.Name}}{{if .Location}} <button class="link" style="max-width:100%;word-break:break-all;white-space:normal" name="entry" value="{{.Index}}" type="submit">{{.Location}}</button>{{end}}</td><td>{{.At}}</td><td>{{.Duration}}</td><td><div class="track"><div class="span" style="left:{{.Left}}%;width:{{.Width}}%"></div></div></td></tr>{{end}}</tbody></table>
</form>{{end}}{{end}}</section>{{end}}`
