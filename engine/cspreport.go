package engine

// Bounded Content Security Policy violation report delivery (CSP3 §5.3:
// report-uri and report-to via Reporting-Endpoints).
//
// Security and availability bounds:
//   - Only http(s) endpoints resolved from header-delivered policies
//     (ParseMeta already drops report-uri from <meta> policies).
//   - Deduplicated per document by (endpoint, directive, blockedURI,
//     disposition), capped at maxCSPReportsPerDoc reports per document,
//     and gated by a non-blocking process-wide concurrency semaphore
//     (cspReportSem): excess reports are dropped without queuing or
//     spawning goroutines.
//   - Sent through the page's netload.Loader with RedirectError (never
//     follows redirects), CacheNoStore, NoCookies for cross-origin
//     endpoints, capped response size (1 KiB, discarded), 5 s timeout,
//     and full local-network / bad-port / mixed-content / strict-egress
//     enforcement.

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"browser/internal/csp"
	"browser/netload"
	"browser/webapi"
)

const (
	maxCSPReportsPerDoc = 32
	maxCSPDedupEntries  = 64
	cspReportTimeout    = 5 * time.Second
	cspReportMaxResp    = 1024
)

// cspReportSem bounds concurrent outgoing CSP report POSTs across the
// whole process. When full, additional reports are dropped immediately.
var cspReportSem = make(chan struct{}, 8)

type cspReportKey struct {
	endpoint   string
	directive  string
	blockedURI string
	reportOnly bool
}

// cspSendReport queues bounded HTTP delivery of one violation report to
// the policy's report-to or report-uri endpoint(s). Loop goroutine only.
func (ds *docState) cspSendReport(v csp.Violation, ev webapi.CSPViolation) {
	if ds == nil || ds.unloaded || v.Policy == nil || ds.p == nil || ds.p.loader == nil {
		return
	}
	if ds.csp.reportSent >= maxCSPReportsPerDoc {
		return
	}
	reportTo, reportURIs := v.Policy.ReportEndpoints(ds.url, ds.csp.endpoints)
	if reportTo == nil && len(reportURIs) == 0 {
		return
	}
	docURI := ev.DocumentURI
	if docURI == "" {
		docURI = webapi.StripURLForReport(ds.url)
	}
	ref := ev.Referrer
	if ref == "" {
		ref = ds.ref.referrer
	}
	disp := "enforce"
	if ev.ReportOnly {
		disp = "report"
	}
	payload := csp.ReportPayload{
		DocumentURI:        docURI,
		Referrer:           ref,
		BlockedURI:         ev.BlockedURI,
		EffectiveDirective: ev.EffectiveDirective,
		ViolatedDirective:  ev.ViolatedDirective,
		OriginalPolicy:     ev.OriginalPolicy,
		Disposition:        disp,
		StatusCode:         ev.StatusCode,
		SourceFile:         ev.SourceFile,
		LineNumber:         ev.LineNumber,
		ColumnNumber:       ev.ColumnNumber,
		Sample:             ev.Sample,
	}
	if reportTo != nil {
		body, err := csp.MarshalReportingAPI(payload, ds.p.loader.UserAgent)
		if err == nil {
			ds.postCSPReport(reportTo, "application/reports+json", body, ev.EffectiveDirective, ev.BlockedURI, ev.ReportOnly)
		}
		return
	}
	body, err := csp.MarshalCSPReport(payload)
	if err != nil {
		return
	}
	for _, ep := range reportURIs {
		if ds.csp.reportSent >= maxCSPReportsPerDoc {
			break
		}
		ds.postCSPReport(ep, "application/csp-report", body, ev.EffectiveDirective, ev.BlockedURI, ev.ReportOnly)
	}
}

func (ds *docState) postCSPReport(endpoint *url.URL, contentType string, body []byte, directive, blockedURI string, reportOnly bool) {
	if endpoint == nil || ds.csp.reportSent >= maxCSPReportsPerDoc {
		return
	}
	key := cspReportKey{
		endpoint:   endpoint.String(),
		directive:  directive,
		blockedURI: blockedURI,
		reportOnly: reportOnly,
	}
	if ds.csp.reportDedup == nil {
		ds.csp.reportDedup = map[cspReportKey]struct{}{}
	}
	if _, dup := ds.csp.reportDedup[key]; dup {
		return
	}
	if len(ds.csp.reportDedup) < maxCSPDedupEntries {
		ds.csp.reportDedup[key] = struct{}{}
	}
	ds.csp.reportSent++

	req := ds.cspReportRequest(endpoint, contentType, body)
	queueCSPReport(ds.ctx, ds.p.loader, req, cspReportSem)
}

func (ds *docState) cspReportRequest(endpoint *url.URL, contentType string, body []byte) netload.Request {
	creds := netload.CredentialsSameOrigin
	if ds.org.IsOpaque() {
		creds = netload.CredentialsOmit
	}
	hdr := make(http.Header, 1)
	hdr.Set("Content-Type", contentType)
	return netload.Request{
		Method:                http.MethodPost,
		URL:                   endpoint,
		Header:                hdr,
		Body:                  body,
		Dest:                  netload.DestEmpty,
		Initiator:             ds.url,
		TopLevel:              ds.top().url,
		InitiatorAddressSpace: ds.addrSpace,
		CrossSiteAncestor:     ds.crossSiteAncestor(),
		Credentials:           creds,
		Redirect:              netload.RedirectError,
		Cache:                 netload.CacheNoStore,
		ReferrerPolicy:        ds.reqRefPolicy(""),
		Referrer:              ds.refURL(),
		NoReferrer:            ds.refNone(),
		MaxBodySize:           cspReportMaxResp,
	}
}

func queueCSPReport(parentCtx context.Context, ld *netload.Loader, req netload.Request, slots chan struct{}) bool {
	select {
	case slots <- struct{}{}:
	default:
		return false
	}
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	go func() {
		defer func() {
			<-slots
			_ = recover()
		}()
		ctx, cancel := context.WithTimeout(parentCtx, cspReportTimeout)
		defer cancel()
		_, _ = ld.Fetch(ctx, req)
	}()
	return true
}
