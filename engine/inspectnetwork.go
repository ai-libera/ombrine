package engine

import (
	"context"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
	"weak"

	"browser/internal/i18n"
	"browser/internal/origin"
	"browser/js"
	"browser/netload"
	"browser/webapi"
)

// InspectResponseSource links a recorded response to its document. Network
// rows and URL strings are intentionally insufficient for this. A navigation
// fetch starts before the document exists, so it must match the response
// actually committed. Weak identities don't pin the old document or the
// (potentially large) original response, even across a reload of the same URL.
type InspectResponseSource struct {
	doc    weak.Pointer[docState]
	nav    weak.Pointer[netload.Response]
	origin origin.Origin
	caller js.DebugLocation
}

// Window fetch/XHR have their own network context, separate from the
// engine resource loader's CSP context. Tag only the top window, without
// changing the policy or lifetime of either context.
type inspectWindowKey struct{}

func (h webHost) InspectWindowContext(ctx context.Context) context.Context {
	ds := h.ds
	if ds.p.cfg.Inspect == nil || ds.parent != nil {
		return ctx
	}
	return context.WithValue(ctx, inspectWindowKey{}, weak.Make(ds))
}

// InspectRequestSource starts the provenance check with the actual fetch
// context and unabridged URL. Called by the recorder on the fetching goroutine.
// The document's parent and effective origin are fixed at creation.
func InspectRequestSource(ctx context.Context, req *netload.Request) InspectResponseSource {
	var source InspectResponseSource
	p := PageFromContext(ctx)
	if p == nil || p.cfg.Inspect == nil || req == nil || !inspectWebURL(req.URL) || req.Download {
		return source
	}
	if req.Dest == netload.DestDocument {
		source.origin = origin.FromURL(req.URL)
		return source
	}
	ds, tagged := cspDocRef(ctx)
	if !tagged {
		w, _ := ctx.Value(inspectWindowKey{}).(weak.Pointer[docState])
		ds = w.Value()
	}
	if ds == nil || ds.p != p || ds.parent != nil || req.Dest == netload.DestIframe ||
		!origin.SameOriginURL(ds.org, req.URL) || req.CrossSiteAncestor ||
		req.Initiator != nil && !origin.SameOriginURL(ds.org, req.Initiator) ||
		req.TopLevel != nil && !origin.SameOriginURL(ds.org, req.TopLevel) {
		return source
	}
	source.doc, source.origin = weak.Make(ds), ds.org
	source.caller = webapi.InspectFetchCaller(ctx)
	return source
}

func inspectWebURL(u *url.URL) bool {
	return u != nil && (u.Scheme == "http" || u.Scheme == "https") &&
		u.Host != "" && len(u.Host) <= 1024 && u.User == nil
}

// Response finishes the recorder's check before it clips URL and redirect
// metadata. A missing or cross-origin hop makes the body unavailable.
func (s InspectResponseSource) Response(resp *netload.Response) InspectResponseSource {
	if s.origin.IsOpaque() || resp == nil || !inspectWebURL(resp.URL) || !origin.SameOriginURL(s.origin, resp.URL) ||
		len(resp.URLList) > 32 || resp.Redirected && len(resp.URLList) < 2 {
		return InspectResponseSource{}
	}
	for _, u := range resp.URLList {
		if !inspectWebURL(u) || !origin.SameOriginURL(s.origin, u) {
			return InspectResponseSource{}
		}
	}
	if s.doc == (weak.Pointer[docState]{}) {
		s.nav = weak.Make(resp)
	}
	// A URL parser may return small substrings of a much larger input.
	// Keep only the bounded origin tuple for the lifetime of the log.
	o := s.origin
	s.origin = origin.Tuple(strings.Clone(o.Scheme()), strings.Clone(o.Host()), strings.Clone(o.Port()))
	return s
}

// InspectNetworkScope is minted on the target loop. Only the matching
// top document may contribute response bytes to the inspector.
type InspectNetworkScope struct {
	source     InspectResponseSource
	page       weak.Pointer[Page]
	generation uint64
}

func inspectNetworkScope(ds *docState) InspectNetworkScope {
	if ds == nil || ds.parent != nil || ds.org.IsOpaque() || !inspectWebURL(ds.url) || agentInternal(ds) || ds.viewSource {
		return InspectNetworkScope{}
	}
	return InspectNetworkScope{
		source: InspectResponseSource{doc: weak.Make(ds), nav: ds.inspectNav, origin: ds.org},
		page:   weak.Make(ds.p), generation: ds.p.AgentGeneration(),
	}
}

func (s InspectNetworkScope) current(p *Page) bool {
	if p == nil || s.page.Value() != p || s.generation != p.AgentGeneration() {
		return false
	}
	ds := p.running.Load()
	return ds != nil && s.source.doc.Value() == ds
}

// Allows checks the binding again at the recorder, under its attachment lock.
func (s InspectNetworkScope) Allows(p *Page, source InspectResponseSource) bool {
	return s.current(p) && s.source.origin.SameOrigin(source.origin) &&
		(source.doc != (weak.Pointer[docState]{}) && source.doc == s.source.doc ||
			source.nav != (weak.Pointer[netload.Response]{}) && source.nav == s.source.nav)
}

// InspectResponse is a bounded copy for one explicitly selected request.
// The agent adapter doesn't attach any bytes to a network list or request
// headers. Binary, incomplete and expired responses have no Text.
type InspectResponse struct {
	Text                                   string
	Binary, Truncated, Incomplete, Expired bool
}

type inspectResponseTarget interface {
	InspectResponse(id int64, scope InspectNetworkScope) (InspectResponse, bool)
}

// InspectTiming records only observed phases. All offsets are from the
// recorder's fetch start. Request is when the final connection became
// available and FirstByte is the first response byte on that connection.
type InspectTiming struct {
	DNS, Connect, TLS  time.Duration
	Request, FirstByte time.Duration
}

// InspectFetchTiming reuses the browser's trace. A timer may cover multiple
// requests (e.g. CORS preflight), so ignore timestamps outside this entry.
func InspectFetchTiming(ctx context.Context, start, end time.Time) *InspectTiming {
	t := webapi.InspectFetchTiming(ctx)
	if t.RequestStart.IsZero() || t.RequestStart.Before(start) || t.RequestStart.After(end) ||
		t.ResponseStart.Before(t.RequestStart) || t.ResponseStart.After(end) {
		return nil
	}
	duration := func(a, b time.Time) time.Duration {
		if a.Before(start) || b.Before(a) || b.After(t.RequestStart) {
			return 0
		}
		return b.Sub(a)
	}
	return &InspectTiming{
		DNS:     duration(t.DomainLookupStart, t.DomainLookupEnd),
		Connect: duration(t.ConnectStart, t.ConnectEnd),
		TLS:     duration(t.SecureConnectionStart, t.ConnectEnd),
		Request: t.RequestStart.Sub(start), FirstByte: t.ResponseStart.Sub(start),
	}
}

type inspectNetworkState struct {
	id    int64
	panel string
	raw   bool
	page  int
}

func (p *Page) inspectNetworkAction(st *inspectDoc, tgt InspectTarget, q, view url.Values) string {
	if st == nil || tgt == nil || !st.snap.Answered || st.snap.Internal ||
		st.snap.page != tgt.Page() || !st.snap.network.current(tgt.Page()) ||
		inspectViewName(view) != "network" || q.Get("document") != strconv.FormatUint(st.document, 10) {
		return ""
	}
	if lastValue(q["op"]) == "nethar" {
		return p.copyInspectHAR(st, tgt, view)
	}
	n, err := strconv.ParseInt(view.Get("req"), 10, 64)
	if err != nil || n <= 0 || q.Get("request") != strconv.FormatInt(n, 10) {
		return ""
	}
	state := &st.network
	if state.id != n {
		*state = inspectNetworkState{id: n}
	}
	switch lastValue(q["cmd"]) {
	case "source":
		// Resolve the call site from this request again. No script
		// name, URL or position is accepted from a form.
		r, ok := tgt.Request(n)
		c := r.Source.caller
		if ok && st.snap.Scripting && st.snap.network.Allows(tgt.Page(), r.Source) && st.openSource(c.SourceID, c.Line, c.Column) {
			q.Set("view", "sources")
			q.Del("req")
		}
	case "headers":
		state.panel = ""
	case "response", "timing":
		state.panel = lastValue(q["cmd"])
	case "pretty", "raw":
		if state.panel == "response" {
			state.raw = lastValue(q["cmd"]) == "raw"
			state.page = 0
		}
	case "previous":
		state.page = max(0, state.page-1)
	case "next":
		state.page = min(state.page+1, inspectBodyLimit)
	case "seek":
		if page, err := strconv.Atoi(q.Get("bodypage")); err == nil && state.panel == "response" && page > 0 && page <= inspectBodyLimit {
			state.page = page - 1
		}
	}
	return ""
}

// Compact labels shared by Network and Performance. Resolve the exact
// registered script first. A name is only ever used for display.
func (st *inspectDoc) locationLabel(c js.DebugLocation) string {
	i := st.scriptIndex(c.SourceID)
	if c.Line < 1 || c.Column < 1 || i == 0 {
		return ""
	}
	src := st.snap.Sources[i-1]
	name, line, col := src.Name, c.Line, c.Column
	// No snippet is needed here, even for hundreds of profile entries.
	if m := st.sourceMap(src).decoded; m != nil {
		if p, ok := m.original(line, col); ok {
			name, line, col = m.files[p.file].Name, p.srcLine, p.srcColumn
		}
	}
	// Leave credentials, queries and opaque URLs out of this label.
	label := "#" + strconv.Itoa(i)
	if u, err := url.Parse(name); err == nil && u.Opaque == "" {
		if base := path.Base(u.EscapedPath()); base != "." && base != "/" {
			label = agentClean(base, 128)
		}
	}
	return label + ":" + strconv.Itoa(line) + ":" + strconv.Itoa(col)
}

func (st *inspectDoc) networkDetail(d *inspectPageData, tgt InspectTarget, snap inspectSnap) {
	s := &st.network
	dt := d.Detail
	if !snap.Answered || snap.Internal || !snap.network.current(tgt.Page()) {
		return
	}
	dt.Views = true
	if snap.Scripting && snap.network.Allows(tgt.Page(), dt.source) {
		dt.Caller = st.locationLabel(dt.source.caller)
	}
	if s.id != dt.N {
		return
	}
	dt.Panel = s.panel
	if s.panel == "timing" && !snap.network.Allows(tgt.Page(), dt.source) {
		dt.Timings = dt.Timings[:min(1, len(dt.Timings))] // total only
		dt.TimingNote = i18n.T("inspectnetwork.no_phases", "No phase measurements are available for this request.")
	}
	if s.panel != "response" {
		return
	}
	if dt.pending {
		dt.Response.Note = i18n.T("inspectnetwork.pending", "Waiting for the complete response…")
		return
	}
	if dt.Error != "" {
		dt.Response.Note = dt.Error
		return
	}
	r, ok := tgt.(inspectResponseTarget)
	if ok && snap.network.Allows(tgt.Page(), dt.source) {
		v, allowed := r.InspectResponse(dt.N, snap.network)
		if allowed && snap.network.current(tgt.Page()) {
			dt.Response = s.response(v, dt.mime)
			return
		}
	}
	dt.Response.Note = i18n.T("inspectnetwork.scope", "Only same-origin responses of the current top document are available.")
}

// Timings up to the final connection include redirects and queueing. DNS,
// connection and TLS are nested measurements, not additional durations.
func inspectPhaseRows(r InspectRequest, now time.Time) ([]inspectKV, string) {
	dur := r.elapsed(now)
	ms := func(d time.Duration) string {
		return strconv.FormatFloat(float64(d)/float64(time.Millisecond), 'f', 2, 64) + " ms"
	}
	rows := []inspectKV{{i18n.T("inspectpage.k_duration", "Duration"), ms(dur)}}
	if r.FromCache {
		return rows, i18n.T("inspectpage.from_cache", "served from the HTTP cache")
	}
	t := r.Timing
	if t == nil || t.Request < 0 || t.FirstByte < t.Request || t.FirstByte > dur {
		return rows, i18n.T("inspectnetwork.no_phases", "No phase measurements are available for this request.")
	}
	rows = append(rows,
		inspectKV{i18n.T("inspectnetwork.setup", "Setup and redirects"), ms(t.Request)},
		inspectKV{i18n.T("inspectnetwork.wait", "Request to first byte"), ms(t.FirstByte - t.Request)},
		inspectKV{i18n.T("inspectnetwork.receive", "Receiving response"), ms(dur - t.FirstByte)})
	if t.DNS > 0 {
		rows = append(rows, inspectKV{i18n.T("inspectnetwork.dns", "DNS lookup (in setup)"), ms(t.DNS)})
	}
	if t.Connect > 0 {
		rows = append(rows, inspectKV{i18n.T("inspectnetwork.connect", "Connection (in setup)"), ms(t.Connect)})
	}
	if t.TLS > 0 {
		rows = append(rows, inspectKV{i18n.T("inspectnetwork.tls", "TLS (in connection)"), ms(t.TLS)})
	}
	return rows, ""
}
