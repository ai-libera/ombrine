package agent

import "browser/engine"

// The human console (engine about:inspect) reads the same recorder as the
// MCP tools: Recorder.Inspect adapts it to engine.InspectTarget.

// AttachedPage returns the page r observes (nil: none).
func (r *Recorder) AttachedPage() *engine.Page {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.page
}

// Inspect returns r as the inspected tab of about:inspect.
func (r *Recorder) Inspect() engine.InspectTarget { return inspectTarget{r} }

type inspectTarget struct{ r *Recorder }

func (t inspectTarget) Page() *engine.Page { return t.r.AttachedPage() }

// ConsoleSummary lets a live inspector check the last displayed sequence
// and the error badge without copying up to 1,000 messages each tick.
// The sequence of an empty log is zero, including after ClearConsole.
func (t inspectTarget) ConsoleSummary() (last int64, errors int) {
	t.r.mu.Lock()
	defer t.r.mu.Unlock()
	entries := t.r.console.buf
	if n := len(entries); n > 0 {
		last = entries[n-1].Seq
	}
	for i := range entries {
		if entries[i].Level == "error" {
			errors++
		}
	}
	return
}

func (t inspectTarget) Console(since int64, max int) []engine.InspectConsoleEntry {
	es := t.r.Console(since, "", max)
	out := make([]engine.InspectConsoleEntry, len(es))
	for i, e := range es {
		out[i] = engine.InspectConsoleEntry{Seq: e.Seq, Time: e.Time, Level: e.Level, Text: e.Text, Error: e.Error, Nav: e.Nav, Details: e.details}
	}
	return out
}

func (t inspectTarget) Network() []engine.InspectRequest {
	es := t.r.Network()
	out := make([]engine.InspectRequest, len(es))
	for i, e := range es {
		out[i] = inspectRequest(e, false)
	}
	return out
}

func (t inspectTarget) Request(id int64) (engine.InspectRequest, bool) {
	e, _, ok := t.r.NetEntry(id)
	if !ok {
		return engine.InspectRequest{}, false
	}
	return inspectRequest(e, true), true
}

// InspectResponse copies a single completed text body for the active
// inspector. It never consults a URL, the cache or the network.
func (t inspectTarget) InspectResponse(id int64, scope engine.InspectNetworkScope) (engine.InspectResponse, bool) {
	r := t.r
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.netByID[id]
	var v engine.InspectResponse
	if e == nil || !scope.Allows(r.page, e.source) {
		return v, false
	}
	switch {
	case e.bodyExpired:
		v.Expired = true
	case !e.Done || e.streaming || e.settling || e.incomplete || e.Err != "" || e.Blocked:
		v.Incomplete = true
	case e.Size == 0:
		// A 204 or HEAD reply is empty even without a text content type.
	case !textLike(e.MIME, e.RespHeaders):
		v.Binary = true
	case len(e.preview) > 0:
		v.Text, v.Truncated = string(e.preview), true
	case int64(len(e.body)) != e.Size:
		v.Incomplete = true
	default:
		v.Text = string(e.body)
	}
	return v, true
}

func (t inspectTarget) Clear(console, network bool) {
	if console {
		t.r.ClearConsole()
	}
	if network {
		t.r.ClearNetwork()
	}
}

// inspectRequest converts a copy of a recorder entry (headers only with
// details: the header maps are shared and never modified after the
// entry finished).
func inspectRequest(e *NetEntry, details bool) engine.InspectRequest {
	r := engine.InspectRequest{ID: e.ID, Start: e.Start, Duration: e.Duration, Done: e.Done, Method: e.Method, URL: e.URL,
		Dest: e.Dest, Initiator: e.Initiator, Status: e.Status, StatusText: e.StatusText, MIME: e.MIME, Proto: e.Proto,
		FromCache: e.FromCache, Streamed: e.Streamed, Streaming: e.streaming, Size: e.Size, Err: e.Err, Blocked: e.Blocked, Nav: e.Nav}
	r.Settling, r.Incomplete, r.Source = e.settling, e.incomplete, e.source
	if e.timing != nil {
		timing := *e.timing
		r.Timing = &timing
	}
	if details {
		r.Redirects = append([]string(nil), e.Redirects...)
		r.ReqHeaders, r.RespHeaders = e.ReqHeaders.Clone(), e.RespHeaders.Clone()
		if c := e.curl; c != nil {
			r.Curl = &engine.InspectCurl{Body: append([]byte(nil), c.body...), BodySize: e.ReqBodySize, URL: e.URL,
				URLClipped: c.urlClipped, HdrClipped: c.hdrClipped, Referer: c.referer, CookieSite: c.cookieSite,
				TopNav: c.topNav, NoCookies: c.noCookies}
			if c.urlClipped {
				r.Curl.URL = c.fullURL
			}
		}
	}
	return r
}
