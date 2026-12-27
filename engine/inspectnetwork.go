package engine

import (
	"context"
	"net/url"
	"strings"
	"time"
	"weak"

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
