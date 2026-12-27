package engine

import (
	"cmp"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"browser/js"
)

// A sample is an instruction-dispatch observation, not a duration.
// Group by the exact generated declaration, never by display name or by
// the instruction at which a sample happened to interrupt that function.
type inspectSampleGroup struct {
	sample, frame, last int
	self, total         int
}

type inspectSampleRow struct {
	Name, Location, Title string
	Entry, Self, Total    int
	Open                  bool
	where                 js.DebugLocation
}

type inspectSamplePanel struct {
	Count, Missing, Selected int
	Clipped, Limited         bool
	Rows, Stack              []inspectSampleRow
}

func (d *inspectSamplePanel) group(samples []js.DebugSample, sources []inspectSource) []inspectSampleGroup {
	registered := make(map[[32]byte]bool, len(sources))
	for _, src := range sources {
		if src.SourceID != ([32]byte{}) {
			registered[src.SourceID] = true
		}
	}
	byDeclaration := make(map[js.DebugLocation]int)
	var groups []inspectSampleGroup
	for i, sample := range samples {
		if len(sample.Frames) == 0 {
			d.Missing++
			continue
		}
		d.Clipped = d.Clipped || sample.Truncated
		for j, f := range sample.Frames {
			loc := f.Declaration
			if !registered[loc.SourceID] || loc.Line < 1 || loc.Column < 1 ||
				f.Location.SourceID != loc.SourceID || f.Location.Line < 1 || f.Location.Column < 1 {
				if j == 0 {
					d.Missing++
				} else {
					d.Clipped = true
				}
				break
			}
			index, ok := byDeclaration[loc]
			if !ok {
				index = len(groups)
				byDeclaration[loc] = index
				groups = append(groups, inspectSampleGroup{sample: i, frame: j, last: -1})
			}
			g := &groups[index]
			// A recursive function can occur at several depths in one
			// sample. Total counts that stack just once.
			if g.last != i {
				g.total++
				g.last = i
			}
			if j == 0 {
				// Prefer a stack showing the function itself running.
				if g.self == 0 {
					g.sample, g.frame = i, j
				}
				g.self++
			}
		}
	}
	slices.SortStableFunc(groups, func(a, b inspectSampleGroup) int {
		return cmp.Or(cmp.Compare(b.self, a.self), cmp.Compare(b.total, a.total))
	})
	return groups[:min(8, len(groups))]
}

func (st *inspectDoc) sampleRow(f js.DebugSampleFrame, loc js.DebugLocation) inspectSampleRow {
	name := inspectText(f.Name, 128)
	label := st.locationLabel(loc)
	return inspectSampleRow{
		Name: shortProfileLabel(name), Location: shortProfileLabel(label),
		Title: strings.TrimSpace(name + " " + label), where: loc,
	}
}

func (st *inspectDoc) samplePanel(s inspectSnap) *inspectSamplePanel {
	d := &inspectSamplePanel{Count: len(s.Samples), Limited: len(s.Samples) >= inspectProfileLimit}
	if !st.profileLinks(s) {
		return d
	}
	for _, g := range d.group(s.Samples, s.Sources) {
		sample := s.Samples[g.sample]
		f := sample.Frames[g.frame]
		row := st.sampleRow(f, f.Declaration)
		// The bounded sample and frame indices, not a script name, form
		// the button identity. A resort cannot retarget an old button.
		row.Entry = g.sample*12 + g.frame + 1
		row.Self, row.Total = g.self, g.total
		row.Open = st.profile.selected == row.Entry
		d.Rows = append(d.Rows, row)
		if !row.Open {
			continue
		}
		d.Selected = row.Entry
		for i, frame := range sample.Frames {
			site := st.sampleRow(frame, frame.Location)
			if site.Location == "" || frame.Location.SourceID != frame.Declaration.SourceID {
				break
			}
			site.Entry, site.Open = i+1, i == g.frame
			d.Stack = append(d.Stack, site)
		}
	}
	return d
}

// Re-resolve the current, already displayed rows. No frame names, URLs,
// script IDs or source coordinates can be supplied by a form.
func (st *inspectDoc) sampleAction(q url.Values, cmd string) {
	if !st.snap.Sampled || !st.profileLinks(st.snap) {
		return
	}
	d := st.samplePanel(st.snap)
	if cmd == "stack" {
		for _, row := range d.Rows {
			if q.Get("entry") == strconv.Itoa(row.Entry) {
				st.profile.selected = row.Entry
				if row.Open {
					st.profile.selected = 0
				}
				return
			}
		}
		return
	}
	if d.Selected == 0 || q.Get("stack") != strconv.Itoa(d.Selected) {
		return
	}
	for _, row := range d.Stack {
		if q.Get("entry") == strconv.Itoa(row.Entry) {
			loc := row.where
			if st.openSource(loc.SourceID, loc.Line, loc.Column) {
				q.Set("view", "sources")
			}
			return
		}
	}
}

// Inside the Performance panel. The sample and duration tables share
// neither units nor row identifiers.
const inspectSampleHTML = `
{{$recording:=.Recording}}{{with .Samples}}
<div class="bar"><strong>{{T "inspectsamples.work" "JS interpreter samples"}} · {{.Count}}</strong>
{{if .Missing}}<span>{{T "inspectsamples.missing" "Unavailable samples"}} · {{.Missing}}</span>{{end}}
{{if .Clipped}}<span class="note">{{T "inspectsamples.clipped" "Some stacks are incomplete."}}</span>{{end}}
{{if .Limited}}<span class="note">{{T "inspectsamples.limit" "Sample limit reached."}}</span>{{end}}</div>
{{if .Rows}}
<form method="post" action="about:inspect">
<input type="hidden" name="op" value="profile"><input type="hidden" name="cmd" value="stack"><input type="hidden" name="document" value="{{$.Document}}"><input type="hidden" name="recording" value="{{$recording}}">
<table class="net" style="max-width:760px;margin:6px 0">
<thead><tr><th>{{T "inspectsamples.select" "Select a function to see a sampled stack"}}</th><th class="num" style="width:1%">{{T "inspectsamples.self" "Self"}}</th><th class="num" style="width:1%">{{T "inspectsamples.total" "Total"}}</th></tr></thead>
<tbody>{{range .Rows}}<tr><td style="word-break:break-all">
<button type="submit" class="link" style="max-width:100%;word-break:break-all;white-space:normal" name="entry" value="{{.Entry}}" aria-expanded="{{if .Open}}true{{else}}false{{end}}" title="{{.Title}}">{{if .Open}}▾{{else}}▸{{end}} <strong>{{if .Name}}{{.Name}}{{else}}{{T "inspectpage.anonymous" "anonymous"}}{{end}}</strong> {{.Location}}</button></td>
<td class="num">{{.Self}}</td><td class="num">{{.Total}}</td></tr>{{end}}</tbody></table>
</form>
{{if .Stack}}
<form method="post" action="about:inspect">
<input type="hidden" name="op" value="profile"><input type="hidden" name="cmd" value="sampleframe"><input type="hidden" name="document" value="{{$.Document}}"><input type="hidden" name="recording" value="{{$recording}}"><input type="hidden" name="stack" value="{{.Selected}}">
<strong>{{T "inspectsamples.stack" "Sampled stack · active function first"}}</strong>
<table class="net" style="max-width:760px;margin:6px 0"><tbody>
{{range .Stack}}<tr><td class="num" style="width:1%">{{.Entry}}</td><td style="word-break:break-all">{{if .Open}}<strong>{{end}}{{if .Name}}{{.Name}}{{else}}{{T "inspectpage.anonymous" "anonymous"}}{{end}}{{if .Open}}</strong>{{end}}
<button class="link" style="max-width:100%;word-break:break-all;white-space:normal" name="entry" value="{{.Entry}}" type="submit" title="{{.Title}}">{{.Location}}</button></td></tr>{{end}}
</tbody></table></form>{{end}}{{end}}
<div class="note">{{T "inspectsamples.hint" "Sampled by instruction count. Self counts the active function. Total counts each stack containing it once."}}</div>
{{end}}`
