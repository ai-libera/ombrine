package engine

import (
	"context"
	"errors"
	"html"
	"io"
	"net"
	"net/url"
	"runtime"
	"strings"
	"syscall"

	"browser/internal/i18n"
	"browser/netload"
)

// Network error pages and the security state the address bar shows for
// them. A failure is classified from its type (errors.Is/As through the
// wrapping), never from its text: the text carries the URL and server
// messages, so "http://host/tls:" must not read as a TLS failure.

// PageSecurity is the security state of the top-level document whose URL
// Config.OnURL reports (Config.OnSecurity). The zero value is a document
// the site delivered: the UI derives the icon from the URL's scheme.
type PageSecurity struct {
	// ErrorPage: the browser's error page stands in for a document that
	// failed to load; the site sent nothing, so there is no padlock.
	ErrorPage bool
	// CertError: the load failed on TLS or certificate verification. The
	// address bar shows "Not secure", as Chromium does on certificate
	// error pages.
	CertError bool
	// Pending: the URL is that of a navigation that has not committed
	// (one the user started, or the first navigation of a tab opened by
	// a page: navui.go shownWhilePending). Nothing was delivered from it
	// yet and the previous document is still shown and running, so the
	// UI shows no padlock and no indicator of the page (reader view,
	// translation) for it: the security indicator, the site information
	// and the permissions belong to Committed, the document on screen
	// (Chromium: a pending entry has no SSL status). ErrorPage and
	// CertError are then false.
	Pending bool
	// Committed is the document on screen while Pending (zero value: no
	// document yet, a new tab).
	Committed CommittedDoc
}

// CommittedDoc is the committed top-level document of a page with a
// pending navigation (PageSecurity.Committed).
type CommittedDoc struct {
	URL       string // as the address bar shows it (view-source: included)
	ErrorPage bool   // as PageSecurity.ErrorPage
	CertError bool   // as PageSecurity.CertError
}

// pageSecurityFor is the state of a document committed for a navigation
// that ended with err (nil: a delivered document).
func pageSecurityFor(err error) PageSecurity {
	if err == nil {
		return PageSecurity{}
	}
	return PageSecurity{ErrorPage: true, CertError: netload.IsTLSError(err)}
}

// historyTitled reports whether ds's title may become the title of its
// URL in the profile history (render.go) and its icon the favicon of its
// site (favicon.go): only a document the site delivered. The browser's
// error and interstitial pages (network errors, certificate errors,
// HTTPS-Only, secure DNS, blocked and dangerous sites, form
// resubmission, "This page used too much memory": all committed with an
// error, docBF.errorPage), its pages about a response it cannot display
// (browserPage) and the source view keep the URL's real title: a tab the
// memory governor stopped must not rename the site in history and on the
// new tab page.
func (ds *docState) historyTitled() bool {
	return ds != nil && !ds.bf.errorPage && !ds.browserPage && !ds.viewSource && ds.parent == nil
}

// netErrorKind classifies err for the error page.
type netErrorKind int

const (
	netErrOther netErrorKind = iota
	netErrMemory
	netErrTLS
	netErrDNS
	netErrRefused
	netErrTimeout
	netErrReset
	netErrRedirects
)

const (
	// Winsock error codes (Go's syscall.ECONN* on Windows are POSIX stubs,
	// not the Winsock WSAE* values returned by net.Dial/Read).
	wsaEConnAborted = syscall.Errno(10053)
	wsaEConnReset   = syscall.Errno(10054)
	wsaEConnRefused = syscall.Errno(10061)
)

func isConnRefused(err error) bool {
	if errors.Is(err, syscall.ECONNREFUSED) {
		return true
	}
	return runtime.GOOS == "windows" && errors.Is(err, wsaEConnRefused)
}

func isConnReset(err error) bool {
	if errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNABORTED) {
		return true
	}
	return runtime.GOOS == "windows" && (errors.Is(err, wsaEConnReset) || errors.Is(err, wsaEConnAborted))
}

func classifyNetError(err error) netErrorKind {
	var dns *net.DNSError
	var ne net.Error
	switch {
	case errors.Is(err, ErrOutOfMemory): // membudget.go
		return netErrMemory
	case netload.IsTLSError(err):
		return netErrTLS
	case errors.As(err, &dns) && dns.IsNotFound:
		return netErrDNS
	case isConnRefused(err):
		return netErrRefused
	case errors.Is(err, netload.ErrTimeout) || errors.Is(err, context.DeadlineExceeded) ||
		errors.As(err, &ne) && ne.Timeout():
		return netErrTimeout
	case isConnReset(err) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF):
		return netErrReset
	case errors.Is(err, netload.ErrTooManyRedirects):
		return netErrRedirects
	}
	return netErrOther
}

// netErrorTitle is the heading of the error page for err.
func netErrorTitle(err error) string {
	switch classifyNetError(err) {
	case netErrMemory:
		return i18n.T("neterror.memory_title", "This page used too much memory")
	case netErrTLS:
		return i18n.T("neterror.tls_title", "Secure connection failed")
	case netErrDNS:
		return i18n.T("neterror.dns_title", "Server not found")
	case netErrRefused:
		return i18n.T("neterror.refused_title", "Unable to connect")
	case netErrTimeout:
		return i18n.T("neterror.timeout_title", "The connection timed out")
	case netErrReset:
		return i18n.T("neterror.reset_title", "The connection was reset")
	case netErrRedirects:
		return i18n.T("neterror.redirects_title", "The page isn't redirecting properly")
	}
	return i18n.T("neterror.other_title", "Unable to load page")
}

// netErrorHint is the error page's advice for err ("" if none).
func netErrorHint(err error) string {
	switch classifyNetError(err) {
	case netErrTLS:
		return i18n.T("neterror.tls_hint", "The page can't be shown because the authenticity of the data received could not be verified. Contact the website owners to tell them about this problem.")
	case netErrDNS:
		return i18n.T("neterror.dns_hint", "Check the address for typing errors, and check your network connection.")
	case netErrRefused:
		return i18n.T("neterror.refused_hint", "The site could be temporarily unavailable or too busy. Try again in a few moments.")
	case netErrTimeout:
		return i18n.T("neterror.timeout_hint", "The server is taking too long to respond. Check your network connection, then try again.")
	case netErrReset:
		return i18n.T("neterror.reset_hint", "The network link was interrupted while the page was loading. Try again.")
	case netErrRedirects:
		return i18n.T("neterror.redirects_hint", "The site is redirecting the request in a way that will never complete. Clearing the site's cookies may help.")
	}
	return ""
}

// isOfflineNetError reports whether err is a connection/network failure
// where the offline Deep run game should be offered (never TLS/cert
// warnings, out-of-memory stops, or redirect loops).
func isOfflineNetError(err error) bool {
	if err == nil {
		return false
	}
	switch classifyNetError(err) {
	case netErrMemory, netErrTLS, netErrRedirects:
		return false
	case netErrDNS, netErrRefused, netErrTimeout, netErrReset:
		return true
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return true
	}
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "dial" {
		return true
	}
	return false
}

// netErrorPageHTML is the error page of a load of u that failed with err
// (errorPageHTML in nav.go; secure DNS failures have their own page).
func netErrorPageHTML(u string, err error) string {
	return netErrorPageHTMLWith(u, err, false, 0, false)
}

// netErrorPageFor builds the top-level error page for ds and attaches the
// built-in Deep run game on offline connection failures.
func (p *Page) netErrorPageFor(ds *docState, u *url.URL, err error) string {
	raw := ""
	if u != nil {
		raw = u.String()
	}
	if h, ok := secureDNSErrorPageHTML(raw, err); ok {
		return h
	}
	withGame := ds != nil && ds.parent == nil && isOfflineNetError(err)
	best := 0
	if withGame {
		best = LoadDeepRunBest(p.cfg.Profile)
		ds.attachDeepRun()
	}
	return netErrorPageHTMLWith(raw, err, p.cfg.TextMode, best, withGame)
}

func netErrorPageHTMLWith(u string, err error, textMode bool, best int, withGame bool) string {
	title := netErrorTitle(err) // by error type, never by message text
	msg := err.Error()
	var rle *netload.RevocationListError
	if errors.Is(err, ErrOutOfMemory) {
		msg = i18n.T("neterror.memory_text", "The browser stopped this page because it used too much memory, to keep your other tabs working. Reload to try again.")
	} else if netload.IsCTError(err) {
		msg = i18n.T("ct.reason", "Certificate Transparency failed. The certificate lacks enough valid log signatures.")
	} else if errors.As(err, &rle) {
		msg = i18n.T("neterror.cert_revoked", "The site's certificate (or its issuer) has been revoked")
	}
	hint := ""
	if h := netErrorHint(err); h != "" {
		hint = `<p>` + html.EscapeString(h) + `</p>`
	}
	if errors.Is(err, netload.ErrRootDisabled) {
		msg = i18n.T("cert.disabled", "A root certificate required for this connection is turned off.")
		hint = `<p><a id="root-manager" href="about:certificates">` + html.EscapeString(i18n.T("cert.title", "Certificates")) + `</a></p>`
	}
	retry := ""
	if pu, perr := netload.ParseURL(u); perr == nil && pu != nil && pu.User == nil && (strings.EqualFold(pu.Scheme, "http") || strings.EqualFold(pu.Scheme, "https")) {
		retry = `<p class="retry"><a class="btn" id="neterr-retry" href="` + html.EscapeString(pu.String()) + `">` +
			html.EscapeString(i18n.T("common.retry", "Try again")) + `</a></p>`
	}
	extraCSS := ""
	gameHTML := ""
	if withGame {
		extraCSS = deepRunCSS
		gameHTML = deepRunSectionHTML(textMode, best, true)
	}
	return `<!DOCTYPE html><html lang="` + i18n.Current().Tag() + `"><head>` + internalViewportMeta + `<title>` + html.EscapeString(title) + `</title><style>
body{font-family:sans-serif;background:#f5f5f7;color:#222;margin:0}
.wrap{max-width:640px;margin:8vh auto 36px;padding:0 16px;box-sizing:border-box}
.box{padding:28px 32px;background:#fff;border-radius:8px;box-shadow:0 1px 4px rgba(0,0,0,.15);overflow-wrap:break-word;box-sizing:border-box}
h1{font-size:22px;margin:0 0 12px} p{line-height:1.5} code{word-break:break-all;color:#555}
.retry{margin:16px 0 0}
a.btn{display:inline-block;padding:8px 18px;background:#1a73e8;color:#fff;border-radius:4px;text-decoration:none;font-size:14px}
a.btn:hover{background:#1557b0}
@media (max-width:520px){.wrap{margin:16px auto}.box{padding:18px 16px}}
` + internalDarkCSS + extraCSS + `</style></head><body><div class="wrap"><div class="box" id="neterr-top"><h1>` + html.EscapeString(title) + `</h1><p><code>` + html.EscapeString(u) +
		`</code></p>` + hint + `<p>` + html.EscapeString(msg) + `</p>` + retry + `</div>` + gameHTML + `</div></body></html>`
}
