package engine

import (
	"net/url"
	"slices"
	"strconv"
	"strings"

	"browser/internal/i18n"
	"browser/js"
)

// A definition uses the generated script identity even when a developer
// sets it on a line of an authored source. Only display names are cached
// here, so changed scripts can be shown as unresolved after a reload.
func (st *inspectDoc) activePoints() bool {
	d := st.debug
	return d != nil && d.keep && d.gen == st.snap.gen && !d.session.Stopped() && d.current()
}

func (st *inspectDoc) hasPoint(id [32]byte, line int) bool {
	if !st.activePoints() || line < 1 {
		return false
	}
	for _, p := range st.points {
		if p.Line == line && p.SourceID == id {
			return true
		}
	}
	return false
}

func (st *inspectDoc) addPoint(tgt InspectTarget, point js.DebugBreakpoint) bool {
	if tgt == nil || tgt.Page() != st.snap.page || !st.snap.Scripting || st.snap.Internal || !st.snap.Answered {
		return false
	}
	if !st.activePoints() {
		if !st.startSession(tgt, "pause", point.SourceID, point.Line, []js.DebugBreakpoint{point}) {
			return false
		}
		st.points = []js.DebugBreakpoint{point}
	} else {
		points := slices.Clone(st.points)
		index := slices.IndexFunc(points, func(p js.DebugBreakpoint) bool {
			return p.SourceID == point.SourceID && p.Line == point.Line && p.Exception == point.Exception
		})
		if index >= 0 {
			points[index] = point
		} else if len(points) < js.MaxDebugBreakpoints {
			points = append(points, point)
		} else {
			st.debugError = i18n.T("inspectdebug.full", "Remove a breakpoint before adding another. The limit is {n}.", "n", js.MaxDebugBreakpoints)
			return false
		}
		if !st.debug.session.SetBreakpoints(points) {
			return false
		}
		st.points = points
	}
	st.pointRevision++
	if id := st.scriptIndex(point.SourceID); id != 0 {
		if st.pointNames == nil {
			st.pointNames = make(map[[32]byte]string)
		}
		st.pointNames[point.SourceID] = agentClean(st.snap.Sources[id-1].Name, 256)
	}
	return true
}

// armLine is reached only from a submitted selection in Sources. A
// condition is a small binding test, never arbitrary page JavaScript.
func (st *inspectDoc) armLine(tgt InspectTarget, q url.Values, id [32]byte, line int) bool {
	if !st.acceptsPause(q) || q.Get("revision") != strconv.FormatUint(st.pointRevision, 10) ||
		q.Get("document") != strconv.FormatUint(st.document, 10) || !st.snap.currentDocument() ||
		id == ([32]byte{}) || line < 1 || st.scriptIndex(id) == 0 {
		return false
	}
	mode, once := lastValue(q["mode"]), q.Get("once") == "1"
	switch mode {
	case "drop":
		if st.activePoints() {
			for i, point := range st.points {
				if point.Line == line && point.SourceID == id {
					st.dropPoint(i)
					break
				}
			}
		}
		return false // leave the same source and line selected
	case "", "pause":
	default:
		return false
	}
	condition := strings.TrimSpace(lastValue(q["condition"]))
	if mode != "pause" || once {
		if st.activePoints() || st.pause != nil {
			st.debugError = i18n.T("inspectdebug.keep_first", "Remove active breakpoints before starting a separate recording or a one-time pause.")
			return false
		}
		if condition != "" {
			st.debugError = i18n.T("inspectdebug.keep_condition", "Conditions apply to persistent line breakpoints.")
			return false
		}
		return st.startDebug(tgt, mode, id, line, once)
	}
	if !js.ValidDebugCondition(condition) || agentClean(condition, 0) != condition {
		st.debugError = i18n.T("inspectdebug.bad_condition", "Use a variable name, !name, a strict comparison such as name === 'blue', or a number test such as count >= 3.")
		return false
	}
	return st.addPoint(tgt, js.DebugBreakpoint{SourceID: id, Line: line, Condition: condition})
}

func (st *inspectDoc) pointAction(q url.Values) {
	if !st.activePoints() || !st.acceptsPause(q) || q.Get("revision") != strconv.FormatUint(st.pointRevision, 10) {
		return
	}
	index, err := strconv.Atoi(q.Get("point"))
	if err != nil || index < 0 || index >= len(st.points) {
		return
	}
	p := st.points[index]
	switch q.Get("cmd") {
	case "show":
		if st.openSource(p.SourceID, p.Line, 0) {
			q.Set("view", "sources")
		}
	case "drop":
		st.dropPoint(index)
	}
}

func (st *inspectDoc) dropPoint(index int) {
	if len(st.points) == 1 {
		st.stopDebug()
		return
	}
	id := st.points[index].SourceID
	points := slices.Delete(slices.Clone(st.points), index, index+1)
	if !st.debug.session.SetBreakpoints(points) {
		return
	}
	st.points = points
	st.pointRevision++
	if !slices.ContainsFunc(points, func(other js.DebugBreakpoint) bool { return other.SourceID == id }) {
		delete(st.pointNames, id)
	}
}

type inspectPointRow struct {
	Name, Condition string
	Original        string
	OriginalLine    int
	Line            int
	Hits            uint64
	Exception       bool
	Bound           bool
}

type inspectFrameRow struct {
	Name, Function string
	Line, Column   int
}

type inspectDebuggerData struct {
	PointRevision                uint64
	Points                       []inspectPointRow
	Marker, Exceptions, Multiple bool
	Frames                       []inspectFrameRow
	Frame                        int
	Display                      *inspectSourceLine
	Formatted                    bool
	SelectedCondition            string
	SelectedPoint                bool
	Watches                      []inspectBindingRow
}

func (st *inspectDoc) breakpointData(d *inspectPageData) {
	d.PointRevision = st.pointRevision
	if !st.activePoints() || st.pause == nil && !st.snap.Recording {
		return
	}
	d.Breakpoint = true
	if d.View != "debug" && d.View != "sources" {
		return
	}
	for _, p := range st.debug.session.Breakpoints() {
		row := inspectPointRow{Line: p.Line, Condition: inspectText(p.Condition, 256), Hits: p.Hits, Exception: p.Exception}
		if p.Line != 0 {
			row.Name = st.pointNames[p.SourceID]
			row.Bound = st.scriptIndex(p.SourceID) != 0
			if loc, ok := st.authoredLocation(p.SourceID, p.Line, 0); ok {
				row.Original, row.OriginalLine = loc.Name, loc.Line
			}
		} else if p.Exception {
			d.Exceptions = true
		} else {
			d.Marker = true
		}
		d.Points = append(d.Points, row)
	}
	d.Multiple = len(d.Points) > 1
	if len(d.Points) == 1 {
		d.TraceLine = d.Points[0].Line
		if original := d.Points[0].OriginalLine; original != 0 {
			d.TraceLine = original
		}
		d.Hits = d.Points[0].Hits
	}
}

// Match the position that Open in Sources selects. Keep the generated
// coordinates on the underlying step for setting and matching breakpoints.
func (st *inspectDoc) formattedPosition(id [32]byte, line, column int) (int, int) {
	if s := &st.source; s.pretty != nil && s.id > 0 && s.id == st.scriptIndex(id) {
		return s.pretty.display(line, column)
	}
	return 0, 0
}

func (st *inspectDoc) traceData(d *inspectPageData) {
	d.Trace.Name = agentClean(d.Trace.Name, 256)
	d.Trace.Source = inspectText(d.Trace.Source, 1200)
	d.Trace.Arguments = inspectText(d.Trace.Arguments, 4096)
	d.Trace.Stack = inspectText(d.Trace.Stack, 8192)
	d.Trace.Exception = inspectText(d.Trace.Exception, 1024)
	d.CanOpenSource = d.Trace.Line > 0 && st.scriptIndex(d.Trace.SourceID) != 0
	if loc, ok := st.authoredLocation(d.Trace.SourceID, d.Trace.Line, d.Trace.Column); ok {
		d.Display = &loc
	} else if line, col := st.formattedPosition(d.Trace.SourceID, d.Trace.Line, d.Trace.Column); line > 0 {
		text := st.source.pretty.rowText(line)
		d.Formatted = true
		d.Display = &inspectSourceLine{
			Name: d.Trace.Name, Line: line, Column: col,
			Text: inspectSourceSnippet(text, utf16ToByte(text, col-1), 1024),
		}
	}
}

func (st *inspectDoc) pauseData(d *inspectPageData) {
	d.Paused, d.PauseID, d.Frame = true, st.pauseID, st.frame
	d.Trace = st.selectedFrame()
	st.traceData(d)
	if d.View != "debug" {
		return
	}
	for i, name := range st.watches {
		value, ok := st.lookupLocal(name)
		if !ok {
			value = "—"
		}
		d.Watches = append(d.Watches, st.bindingRow("w"+strconv.Itoa(i), name, value))
	}
	for i, v := range d.Trace.Locals {
		d.Locals = append(d.Locals, st.bindingRow("l"+strconv.Itoa(i), v.Name, v.Value))
	}
	for _, f := range d.Trace.Frames {
		row := inspectFrameRow{
			Name: agentClean(f.Name, 256), Function: agentClean(f.Function, 128),
			Line: f.Line, Column: f.Column,
		}
		if loc, ok := st.authoredLocation(f.SourceID, f.Line, f.Column); ok {
			row.Name, row.Line, row.Column = loc.Name, loc.Line, loc.Column
		} else if line, col := st.formattedPosition(f.SourceID, f.Line, f.Column); line > 0 {
			row.Line, row.Column = line, col
		}
		d.Frames = append(d.Frames, row)
	}
}
