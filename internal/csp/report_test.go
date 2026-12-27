package csp

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

func TestTrustedTypesEval(t *testing.T) {
	self := Self{Scheme: "https", Host: "a.test"}

	// 'trusted-types-eval' without require-trusted-types-for 'script' does not allow eval.
	l1 := NewList(ParseHeader("script-src 'trusted-types-eval'", Enforce, self)...)
	if len(l1.Policies()[0].Warnings) != 0 {
		t.Fatalf("unexpected warnings for 'trusted-types-eval': %v", l1.Policies()[0].Warnings)
	}
	if r := l1.CheckEval("1+1"); r.Allowed || len(r.Violations) != 1 {
		t.Fatalf("expected eval blocked without require-trusted-types-for, got allowed=%v violations=%d", r.Allowed, len(r.Violations))
	}

	// With enforced require-trusted-types-for 'script' (same policy), eval is allowed.
	l2 := NewList(ParseHeader("script-src 'trusted-types-eval'; require-trusted-types-for 'script'", Enforce, self)...)
	if r := l2.CheckEval("1+1"); !r.Allowed || len(r.Violations) != 0 {
		t.Fatalf("expected eval allowed with 'trusted-types-eval' + enforced require-trusted-types-for, got allowed=%v violations=%d", r.Allowed, len(r.Violations))
	}
	// Wasm compilation is still blocked by 'trusted-types-eval'.
	if r := l2.CheckWasmEval(); r.Allowed {
		t.Fatal("'trusted-types-eval' must not allow wasm-eval")
	}

	// Across two policies: policy 1 has 'trusted-types-eval', policy 2 enforces require-trusted-types-for 'script'.
	l3 := NewList(ParseHeader("script-src 'trusted-types-eval', require-trusted-types-for 'script'", Enforce, self)...)
	if r := l3.CheckEval("1+1"); !r.Allowed || len(r.Violations) != 0 {
		t.Fatalf("expected eval allowed across combined enforced policies, got allowed=%v", r.Allowed)
	}

	// Report-only require-trusted-types-for 'script' does NOT satisfy 'trusted-types-eval'.
	roTT := ParseHeader("require-trusted-types-for 'script'", Report, self)
	enEval := ParseHeader("script-src 'trusted-types-eval'", Enforce, self)
	l4 := NewList(append(enEval, roTT...)...)
	if r := l4.CheckEval("1+1"); r.Allowed {
		t.Fatal("report-only require-trusted-types-for must not satisfy 'trusted-types-eval'")
	}
}

func TestParseReportingEndpointsAndSelection(t *testing.T) {
	base, _ := url.Parse("https://app.test/dir/page.html")
	eps := ParseReportingEndpoints([]string{
		`csp-ep="/csp-reports#frag", other="https://user:pass@collector.test/r", insecure="http://remote.test/r", local="http://127.0.0.1:8080/r", bad="file:///etc/passwd"`,
	}, base)
	if got := eps["csp-ep"]; got == nil || got.String() != "https://app.test/csp-reports" {
		t.Fatalf("csp-ep = %v, want https://app.test/csp-reports", got)
	}
	if got := eps["other"]; got == nil || got.String() != "https://collector.test/r" || got.User != nil {
		t.Fatalf("other = %v, want https://collector.test/r without userinfo", got)
	}
	if eps["insecure"] != nil {
		t.Fatalf("non-loopback http Reporting-Endpoints entry must be ignored, got %v", eps["insecure"])
	}
	if got := eps["local"]; got == nil || got.String() != "http://127.0.0.1:8080/r" {
		t.Fatalf("local loopback endpoint = %v", got)
	}
	if eps["bad"] != nil {
		t.Fatalf("file: endpoint must be rejected, got %v", eps["bad"])
	}

	// report-to takes precedence and suppresses report-uri (CSP3 §5.3).
	self := SelfOf(base)
	p := ParseHeader("default-src 'self'; report-uri /legacy; report-to csp-ep", Enforce, self)[0]
	rt, ru := p.ReportEndpoints(base, eps)
	if rt == nil || rt.String() != "https://app.test/csp-reports" || len(ru) != 0 {
		t.Fatalf("got reportTo=%v reportURI=%v, want only report-to", rt, ru)
	}

	// report-uri alone resolves and caps at MaxReportURIsPerPolicy, ignoring non-http(s).
	p2 := ParseHeader("default-src 'self'; report-uri /r1 /r2 file:///etc/passwd javascript:alert(1) /r3 /r4 /r5 /r1", Enforce, self)[0]
	rt2, ru2 := p2.ReportEndpoints(base, nil)
	if rt2 != nil || len(ru2) != MaxReportURIsPerPolicy {
		t.Fatalf("got reportTo=%v len(reportURI)=%d, want nil and %d", rt2, len(ru2), MaxReportURIsPerPolicy)
	}

	// Meta policies must never emit report-uri endpoints.
	pm := ParseMeta("default-src 'self'; report-uri /r1", self)[0]
	rtm, rum := pm.ReportEndpoints(base, nil)
	if rtm != nil || len(rum) != 0 {
		t.Fatalf("meta policy returned report endpoints: %v %v", rtm, rum)
	}

	// Hostile oversized Reporting-Endpoints does not panic and stays bounded.
	big := strings.Repeat(`a="https://a.test/x", `, 5000)
	_ = ParseReportingEndpoints([]string{big}, base)
}

func TestMarshalReports(t *testing.T) {
	p := ReportPayload{
		DocumentURI:        "https://a.test/page",
		BlockedURI:         "https://evil.test/x.js",
		EffectiveDirective: "script-src-elem",
		OriginalPolicy:     "script-src 'self'; report-uri /r",
		Disposition:        "enforce",
		StatusCode:         200,
	}
	b, err := MarshalCSPReport(p)
	if err != nil {
		t.Fatal(err)
	}
	var leg map[string]map[string]any
	if err := json.Unmarshal(b, &leg); err != nil {
		t.Fatal(err)
	}
	if leg["csp-report"]["blocked-uri"] != "https://evil.test/x.js" {
		t.Fatalf("unexpected legacy report: %s", b)
	}

	b2, err := MarshalReportingAPI(p, "Ombrine")
	if err != nil {
		t.Fatal(err)
	}
	var batch []map[string]any
	if err := json.Unmarshal(b2, &batch); err != nil || len(batch) != 1 || batch[0]["type"] != "csp-violation" {
		t.Fatalf("unexpected reporting API batch: %s (err=%v)", b2, err)
	}
}
