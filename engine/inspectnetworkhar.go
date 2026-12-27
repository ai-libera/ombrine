package engine

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"browser/internal/i18n"
)

// Only the inspector's existing, user-activated POST channel calls this.
// Export the visible filter, never the request details or retained bodies.
func (p *Page) copyInspectHAR(st *inspectDoc, tgt InspectTarget, view url.Values) string {
	scope := st.snap.network
	rows := inspectNetworkRows(&inspectPageData{}, tgt.Network(), view)
	text := inspectTimingHAR(scope, tgt.Page(), rows)
	if !scope.current(tgt.Page()) || p.cur == nil || !p.cur.channelOK() || p.cur.ipage.insp != st {
		return ""
	}
	if text == "" {
		return i18n.T("inspectnetwork.no_har", "No completed same-origin requests in this view.")
	}
	if err := p.cur.sysClipWrite(text); err != nil {
		return i18n.T("inspectcurl.no_clipboard", "Could not copy: the clipboard is not available.")
	}
	return i18n.T("inspectnetwork.copied", "Copied timing HAR without URLs, headers or bodies.")
}

// Build a HAR 1.2 log from a positive list of fields. Page-controlled
// strings (including URL paths, reason phrases and arbitrary method tokens)
// must never reach the clipboard. Numbered placeholder URLs preserve order,
// and a synthetic epoch preserves relative starts without the date or zone.
func inspectTimingHAR(scope InspectNetworkScope, p *Page, rows []InspectRequest) string {
	type object map[string]any
	ms := func(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
	var entries []object
	var first time.Time
	for _, r := range rows {
		if !r.Done || r.Streaming || r.Settling || r.Incomplete || r.Blocked || r.Err != "" ||
			r.Start.IsZero() || r.Duration < 0 || r.Status < 100 || r.Status > 599 ||
			!scope.Allows(p, r.Source) {
			continue
		}
		if first.IsZero() {
			first = r.Start
		}
		method := "OTHER"
		switch r.Method {
		case "GET", "HEAD", "OPTIONS", "POST", "PUT", "DELETE", "PATCH":
			method = r.Method
		}
		proto := ""
		switch r.Proto {
		case "HTTP/1.0", "HTTP/1.1", "HTTP/2", "HTTP/2.0", "HTTP/3", "HTTP/3.0":
			proto = r.Proto
		}
		times := object{"send": 0, "wait": ms(r.Duration), "receive": 0, "comment": "Only total duration was measured."}
		if t := r.Timing; t != nil && !r.FromCache && t.Request >= 0 && t.FirstByte >= t.Request && t.FirstByte <= r.Duration {
			times = object{"blocked": ms(t.Request), "send": 0, "wait": ms(t.FirstByte - t.Request),
				"receive": ms(r.Duration - t.FirstByte), "comment": "Setup includes redirects. Send time is included in wait."}
			if t.DNS >= 0 && t.Connect >= 0 && t.DNS <= t.Request && t.Connect <= t.Request-t.DNS {
				times["blocked"] = ms(t.Request - t.DNS - t.Connect)
				if t.DNS > 0 {
					times["dns"] = ms(t.DNS)
				}
				if t.Connect > 0 {
					times["connect"] = ms(t.Connect)
					if t.TLS > 0 && t.TLS <= t.Connect {
						times["ssl"] = ms(t.TLS)
					}
				}
			}
		}
		entry := object{
			"startedDateTime": time.Unix(0, 0).UTC().Add(r.Start.Sub(first)).Format(time.RFC3339Nano),
			"time":            ms(r.Duration), "cache": object{}, "timings": times,
			"request": object{
				"method": method, "url": "https://example.invalid/request-" + strconv.Itoa(len(entries)+1), "httpVersion": proto,
				"cookies": []object{}, "headers": []object{}, "queryString": []object{}, "headersSize": -1, "bodySize": -1,
			},
			"response": object{
				"status": r.Status, "statusText": http.StatusText(r.Status), "httpVersion": proto,
				"cookies": []object{}, "headers": []object{}, "redirectURL": "", "headersSize": -1, "bodySize": -1,
				"content": object{"size": max(0, r.Size), "mimeType": ""},
			},
		}
		entries = append(entries, entry)
		if len(entries) == inspectMaxRows {
			break
		}
	}
	if len(entries) == 0 {
		return ""
	}
	data, err := json.Marshal(object{"log": object{
		"version": "1.2", "creator": object{"name": "Ombrine", "version": "1"},
		"comment": "Timing export. URLs and start date replaced. Headers, cookies and bodies omitted.",
		"entries": entries,
	}})
	if err != nil || len(data) > 512<<10 {
		return ""
	}
	return string(data)
}
