package engine

import (
	"fmt"
	"runtime/debug"
	"strconv"
	"time"
)

// JS lives in Go's heap. MemoryUsage estimates the top runtime's charge
// between reachability walks. Go's collector and its pauses are shared by
// the whole process. Never force a walk or collection, read process heap
// sizes, or reveal GC events from before the panel was opened.
const inspectGCSamples = 60

type inspectGCMonitor struct {
	seq     int64
	paused  bool
	last    time.Time
	cycles  int64
	pause   time.Duration
	samples []inspectGCSample
}

type inspectGCSample struct {
	at, since   time.Time
	js, cycles  int64
	pause, peak time.Duration
}

func (m *inspectGCMonitor) action(cmd string) {
	switch cmd {
	case "stop", "resume":
		m.paused = cmd == "stop"
		m.last = time.Time{} // exclude the gap
	case "clear":
		*m = inspectGCMonitor{seq: m.seq + 1, paused: m.paused}
	}
}

// Sample when the inspector has a fresh answer and the panel is visible.
// Retain only the counters needed for the next delta and the last minute
// or so of paired samples. No timestamps from the runtime are shown.
func (m *inspectGCMonitor) sample(js int64) {
	now := time.Now()
	if m.paused || (!m.last.IsZero() && now.Sub(m.last) < inspectTickEvery/2) {
		return
	}
	var s debug.GCStats
	debug.ReadGCStats(&s)
	m.appendSample(now, js, s.NumGC, s.PauseTotal, s.Pause...)
}

func (m *inspectGCMonitor) appendSample(now time.Time, js, cycles int64, pause time.Duration, recent ...time.Duration) {
	s := inspectGCSample{at: now, js: max(0, js)}
	if !m.last.IsZero() && cycles >= m.cycles && pause >= m.pause {
		s.since = m.last
		s.cycles = cycles - m.cycles
		s.pause = pause - m.pause
		// ReadGCStats lists newest collections first. Only the cycles
		// since our baseline belong here. The runtime keeps a fixed
		// history, so a long sampling interval can lose the peak.
		if s.cycles > int64(len(recent)) {
			s.peak = -1
		} else {
			for _, p := range recent[:s.cycles] {
				s.peak = max(s.peak, p)
			}
		}
	}
	m.last, m.cycles, m.pause = now, cycles, pause
	m.seq++
	if len(m.samples) == inspectGCSamples {
		m.samples = m.samples[:copy(m.samples, m.samples[1:])]
	}
	m.samples = append(m.samples, s)
}

type inspectGCPanel struct {
	Paused                               bool
	Latest, Change, Peak, Pause, Longest string
	Cycles                               int64
	Rows                                 []inspectGCRow
}

type inspectGCRow struct {
	Time, JS, Pause                 string
	Cycles                          int64
	Height, StopHeight, CycleHeight int
}

func inspectPauseMS(d time.Duration) string {
	return fmt.Sprintf("%.3f ms", float64(d)/float64(time.Millisecond))
}

func (m *inspectGCMonitor) panel() inspectGCPanel {
	v := inspectGCPanel{Paused: m.paused}
	if len(m.samples) == 0 {
		return v
	}
	var peakJS, peakCycles int64
	var peakPause, pause, longest time.Duration
	for _, s := range m.samples {
		v.Cycles += s.cycles
		pause += s.pause
		peakJS = max(peakJS, s.js)
		peakCycles = max(peakCycles, s.cycles)
		peakPause = max(peakPause, s.pause)
		if s.peak < 0 {
			longest = -1
		} else if longest >= 0 {
			longest = max(longest, s.peak)
		}
	}
	first, latest := m.samples[0], m.samples[len(m.samples)-1]
	// Once the window rolls, the oldest sample still includes the
	// collections since its predecessor. Use that interval's start.
	origin := first.since
	if origin.IsZero() {
		origin = first.at
	}
	v.Longest = "—"
	if v.Cycles > 0 && longest >= 0 {
		v.Longest = inspectPauseMS(longest)
	}
	v.Latest, v.Peak, v.Pause = inspectSize(latest.js), inspectSize(peakJS), inspectPauseMS(pause)
	if diff := latest.js - first.js; diff < 0 {
		v.Change = "−" + inspectSize(-diff)
	} else {
		v.Change = "+" + inspectSize(diff)
	}
	height := func(n, peak int64) int {
		if n <= 0 {
			return 0
		}
		return max(1, int(56*float64(n)/float64(peak)))
	}
	// Reserve the graph bars and table rows on the first reading. A new
	// reading only changes text and attributes below the controls. Adding
	// elements every second would trigger the internal page's protection
	// against clicking moved controls on every sample.
	v.Rows = make([]inspectGCRow, inspectGCSamples)
	for i, s := range m.samples {
		v.Rows[len(m.samples)-1-i] = inspectGCRow{
			Time: strconv.FormatFloat(s.at.Sub(origin).Seconds(), 'f', 1, 64) + " s",
			JS:   inspectSize(s.js), Cycles: s.cycles, Pause: inspectPauseMS(s.pause),
			Height: height(s.js, peakJS), CycleHeight: height(s.cycles, peakCycles),
			StopHeight: height(int64(s.pause), int64(peakPause)),
		}
	}
	return v
}

const inspectGCCSS = `
#engine #gc [hidden]{display:none}
#engine .gcgraph{display:flex;flex-direction:row-reverse;align-items:flex-end;justify-content:flex-end;gap:1px;height:56px;background:#80868b10;border-bottom:1px solid #80868b60;margin:2px 0 8px}
#engine .gcgraph span{flex:1;max-width:22px;background:#4285db}
#engine .gccycles span{background:#13917d}
#engine .gcpauses span{background:#dc872b}
`

const inspectGCHTML = `
{{with .GC}}<section id="gc">
<form class="bar" method="post" action="about:inspect"><input type="hidden" name="op" value="enginegc"><input type="hidden" name="document" value="{{$.Document}}">
{{if .Paused}}<button type="submit" name="cmd" value="resume">{{T "inspectpage.resume" "Resume"}}</button>{{else}}<button type="submit" name="cmd" value="stop">{{T "inspectpage.stop" "Stop"}}</button>{{end}}
<button type="submit" name="cmd" value="clear">{{T "inspectpage.clear" "Clear"}}</button>
<span class="note">{{T "inspectpage.gc_scope" "Top document JS estimate. Go GC cycles and pauses cover the whole browser process."}}</span></form>
{{if .Rows}}
<div class="facts">
{{if $.JS}}<div class="fact">JavaScript<strong>{{.Latest}} ({{.Change}})</strong></div>
<div class="fact">{{T "inspectpage.gc_peak" "Peak JS estimate"}}<strong>{{.Peak}}</strong></div>{{end}}
<div class="fact">{{T "inspectpage.gc_cycles" "GC cycles"}}<strong>{{.Cycles}}</strong></div>
<div class="fact">{{T "inspectpage.gc_pause" "GC pause time"}}<strong>{{.Pause}}</strong></div>
<div class="fact">{{T "inspectpage.gc_longest" "Longest GC pause"}}<strong>{{.Longest}}</strong></div>
</div>
<p class="hint">{{T "inspectpage.gc_window" "Up to 60 samples, oldest first. Each graph scales to its own peak. The table shows each interval, newest first."}}</p>
<div aria-hidden="true">
{{if $.JS}}JavaScript<div class="gcgraph">{{range .Rows}}<span{{if .Time}} style="height:{{.Height}}px" title="{{.Time}} · {{.JS}}"{{else}} hidden{{end}}></span>{{end}}</div>{{end}}
{{T "inspectpage.gc_cycles" "GC cycles"}}<div class="gcgraph gccycles">{{range .Rows}}<span{{if .Time}} style="height:{{.CycleHeight}}px" title="{{.Time}} · {{.Cycles}}"{{else}} hidden{{end}}></span>{{end}}</div>
{{T "inspectpage.gc_pause" "GC pause time"}}<div class="gcgraph gcpauses">{{range .Rows}}<span{{if .Time}} style="height:{{.StopHeight}}px" title="{{.Time}} · {{.Pause}}"{{else}} hidden{{end}}></span>{{end}}</div>
</div>
<table class="net"><thead><tr><th>{{T "inspectpage.k_time" "Time"}}</th>{{if $.JS}}<th>JavaScript</th>{{end}}<th>{{T "inspectpage.gc_cycles" "GC cycles"}}</th><th>{{T "inspectpage.gc_pause" "GC pause time"}}</th></tr></thead>
<tbody>{{range .Rows}}<tr{{if not .Time}} hidden{{end}}><td>{{.Time}}</td>{{if $.JS}}<td>{{.JS}}</td>{{end}}<td>{{if .Time}}{{.Cycles}}{{end}}</td><td>{{.Pause}}</td></tr>{{end}}</tbody></table>
{{end}}</section>{{end}}
`
