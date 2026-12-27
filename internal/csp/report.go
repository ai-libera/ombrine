package csp

// CSP violation report endpoints and serialization (CSP3 §5.3, §5.4 and
// Reporting API §2.2 Reporting-Endpoints).
//
// Parsing and formatting are strictly bounded and never panic on hostile
// headers or violation fields.

import (
	"encoding/json"
	"net/netip"
	"net/url"
	"strings"
)

const (
	// MaxReportEndpoints bounds the entries parsed from Reporting-Endpoints.
	MaxReportEndpoints = 32
	// MaxReportURIsPerPolicy bounds the report-uri targets kept per policy.
	MaxReportURIsPerPolicy = 4
	// maxReportingHeaderLen bounds the Reporting-Endpoints header text parsed.
	maxReportingHeaderLen = 16 << 10
	// maxReportURLLen bounds one resolved endpoint URL.
	maxReportURLLen = 2048
	// maxReportFieldLen bounds each string field serialized into a report.
	maxReportFieldLen = 4096
)

// ParseReportingEndpoints parses Reporting-Endpoints response headers
// (RFC 8941 structured dictionary of token="url" members, Reporting API
// §2.2) resolved against base. Only potentially trustworthy http(s) URLs
// (https:, or http: on loopback) are kept, with fragments stripped.
func ParseReportingEndpoints(headers []string, base *url.URL) map[string]*url.URL {
	if len(headers) == 0 {
		return nil
	}
	var out map[string]*url.URL
	budget := maxReportingHeaderLen
	for _, hv := range headers {
		if budget <= 0 {
			break
		}
		if len(hv) > budget {
			hv = hv[:budget]
		}
		budget -= len(hv)
		i := 0
		for i < len(hv) {
			for i < len(hv) && (hv[i] == ' ' || hv[i] == '\t' || hv[i] == ',') {
				i++
			}
			if i >= len(hv) {
				break
			}
			// Member key: RFC 8941 sf-key (lcalpha / "*" *(lcalpha/DIGIT/_/-/./*))
			ks := i
			for i < len(hv) && isSFKeyChar(hv[i]) {
				i++
			}
			key := hv[ks:i]
			if key == "" || i >= len(hv) || hv[i] != '=' {
				i = skipToComma(hv, i)
				continue
			}
			i++ // skip '='
			if i >= len(hv) || hv[i] != '"' {
				i = skipToComma(hv, i)
				continue
			}
			i++ // skip opening '"'
			var raw strings.Builder
			closed := false
			for i < len(hv) {
				c := hv[i]
				i++
				if c == '\\' {
					if i >= len(hv) {
						break
					}
					raw.WriteByte(hv[i])
					i++
					continue
				}
				if c == '"' {
					closed = true
					break
				}
				if c < 0x20 || c > 0x7e {
					closed = false
					break
				}
				if raw.Len() < maxReportURLLen {
					raw.WriteByte(c)
				}
			}
			// Skip optional parameters until next ','
			i = skipToComma(hv, i)
			if !closed || raw.Len() == 0 || raw.Len() >= maxReportURLLen {
				continue
			}
			u := resolveReportURL(base, raw.String(), true)
			if u == nil {
				continue
			}
			if out == nil {
				out = map[string]*url.URL{}
			}
			if _, exists := out[key]; !exists && len(out) >= MaxReportEndpoints {
				continue
			}
			out[key] = u
		}
	}
	return out
}

func isSFKeyChar(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.' || c == '*'
}

func skipToComma(s string, i int) int {
	inQuote := false
	for i < len(s) {
		c := s[i]
		i++
		if inQuote {
			if c == '\\' && i < len(s) {
				i++
			} else if c == '"' {
				inQuote = false
			}
			continue
		}
		if c == '"' {
			inQuote = true
		} else if c == ',' {
			return i
		}
	}
	return i
}

// resolveReportURL parses and resolves raw against base for a CSP report
// target. Only http(s) URLs with a host and no credentials are accepted;
// when trustworthyOnly is true (Reporting-Endpoints), plain http is only
// allowed on loopback.
func resolveReportURL(base *url.URL, raw string, trustworthyOnly bool) *url.URL {
	if raw == "" || len(raw) > maxReportURLLen {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil
	}
	if base != nil {
		u = base.ResolveReference(u)
	}
	s := strings.ToLower(u.Scheme)
	if s != "https" && s != "http" {
		return nil
	}
	if u.Host == "" || u.Opaque != "" {
		return nil
	}
	if trustworthyOnly && s == "http" && !isLoopbackHost(u.Hostname()) {
		return nil
	}
	c := *u
	c.Scheme = s
	c.Fragment, c.RawFragment = "", ""
	c.User = nil
	if len(c.String()) > maxReportURLLen {
		return nil
	}
	return &c
}

func isLoopbackHost(h string) bool {
	h = strings.ToLower(strings.TrimSuffix(strings.Trim(h, "[]"), "."))
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	addr, err := netip.ParseAddr(h)
	return err == nil && addr.Unmap().IsLoopback()
}

// ReportEndpoints returns the resolved report-to endpoint (if report-to
// matches an entry in endpoints) or else the resolved report-uri targets
// of p (CSP3 §5.3: when report-to is present, report-uri is ignored).
func (p *Policy) ReportEndpoints(base *url.URL, endpoints map[string]*url.URL) (reportTo *url.URL, reportURIs []*url.URL) {
	if p == nil {
		return nil, nil
	}
	if d := p.dirs[ReportTo]; d != nil && len(d.value) > 0 {
		if u := endpoints[d.value[0]]; u != nil {
			return u, nil
		}
		// Per CSP3 §5.3 step 6: if report-to is present, report-uri is ignored.
		return nil, nil
	}
	if p.Origin == FromMeta {
		return nil, nil
	}
	d := p.dirs[ReportURI]
	if d == nil || len(d.value) == 0 {
		return nil, nil
	}
	seen := map[string]bool{}
	for _, raw := range d.value {
		if len(reportURIs) >= MaxReportURIsPerPolicy {
			break
		}
		u := resolveReportURL(base, raw, false)
		if u == nil {
			continue
		}
		key := u.String()
		if seen[key] {
			continue
		}
		seen[key] = true
		reportURIs = append(reportURIs, u)
	}
	return nil, reportURIs
}

// ReportPayload carries the stripped violation fields for serialization.
type ReportPayload struct {
	DocumentURI        string
	Referrer           string
	BlockedURI         string
	EffectiveDirective string
	ViolatedDirective  string
	OriginalPolicy     string
	Disposition        string
	StatusCode         uint16
	SourceFile         string
	LineNumber         uint32
	ColumnNumber       uint32
	Sample             string
}

func clampReportField(s string) string {
	if len(s) <= maxReportFieldLen {
		return s
	}
	return s[:maxReportFieldLen]
}

// MarshalCSPReport formats r as a legacy application/csp-report JSON body
// (CSP3 §5.3.1).
func MarshalCSPReport(r ReportPayload) ([]byte, error) {
	type legacyBody struct {
		DocumentURI        string `json:"document-uri"`
		Referrer           string `json:"referrer"`
		ViolatedDirective  string `json:"violated-directive"`
		EffectiveDirective string `json:"effective-directive"`
		OriginalPolicy     string `json:"original-policy"`
		Disposition        string `json:"disposition"`
		BlockedURI         string `json:"blocked-uri"`
		StatusCode         uint16 `json:"status-code"`
		ScriptSample       string `json:"script-sample"`
		SourceFile         string `json:"source-file,omitempty"`
		LineNumber         uint32 `json:"line-number,omitempty"`
		ColumnNumber       uint32 `json:"column-number,omitempty"`
	}
	type envelope struct {
		CSPReport legacyBody `json:"csp-report"`
	}
	violated := r.ViolatedDirective
	if violated == "" {
		violated = r.EffectiveDirective
	}
	disp := r.Disposition
	if disp == "" {
		disp = "enforce"
	}
	return json.Marshal(envelope{CSPReport: legacyBody{
		DocumentURI:        clampReportField(r.DocumentURI),
		Referrer:           clampReportField(r.Referrer),
		ViolatedDirective:  clampReportField(violated),
		EffectiveDirective: clampReportField(r.EffectiveDirective),
		OriginalPolicy:     clampReportField(r.OriginalPolicy),
		Disposition:        disp,
		BlockedURI:         clampReportField(r.BlockedURI),
		StatusCode:         r.StatusCode,
		ScriptSample:       clampReportField(r.Sample),
		SourceFile:         clampReportField(r.SourceFile),
		LineNumber:         r.LineNumber,
		ColumnNumber:       r.ColumnNumber,
	}})
}

// MarshalReportingAPI formats r as an application/reports+json batch
// containing one csp-violation report (Reporting API / CSP3 §5.3.2).
func MarshalReportingAPI(r ReportPayload, userAgent string) ([]byte, error) {
	type apiBody struct {
		DocumentURL        string `json:"documentURL"`
		Referrer           string `json:"referrer"`
		BlockedURL         string `json:"blockedURL"`
		EffectiveDirective string `json:"effectiveDirective"`
		OriginalPolicy     string `json:"originalPolicy"`
		Disposition        string `json:"disposition"`
		StatusCode         uint16 `json:"statusCode"`
		Sample             string `json:"sample"`
		SourceFile         string `json:"sourceFile,omitempty"`
		LineNumber         uint32 `json:"lineNumber,omitempty"`
		ColumnNumber       uint32 `json:"columnNumber,omitempty"`
	}
	type entry struct {
		Age       int     `json:"age"`
		Type      string  `json:"type"`
		URL       string  `json:"url"`
		UserAgent string  `json:"user_agent"`
		Body      apiBody `json:"body"`
	}
	disp := r.Disposition
	if disp == "" {
		disp = "enforce"
	}
	docURL := clampReportField(r.DocumentURI)
	return json.Marshal([]entry{{
		Age:       0,
		Type:      "csp-violation",
		URL:       docURL,
		UserAgent: clampReportField(userAgent),
		Body: apiBody{
			DocumentURL:        docURL,
			Referrer:           clampReportField(r.Referrer),
			BlockedURL:         clampReportField(r.BlockedURI),
			EffectiveDirective: clampReportField(r.EffectiveDirective),
			OriginalPolicy:     clampReportField(r.OriginalPolicy),
			Disposition:        disp,
			StatusCode:         r.StatusCode,
			Sample:             clampReportField(r.Sample),
			SourceFile:         clampReportField(r.SourceFile),
			LineNumber:         r.LineNumber,
			ColumnNumber:       r.ColumnNumber,
		},
	}})
}
