package webapi

import (
	"strings"

	"browser/internal/origin"
)

// HTML §8.9.1.2 "Custom scheme handlers" safelisted schemes (plus
// Blink's ftp/ftps/sftp entries).
var protocolHandlerSafelist = map[string]bool{
	"bitcoin": true, "cabal": true, "dat": true, "did": true, "doi": true,
	"dweb": true, "ethereum": true, "ftp": true, "ftps": true, "geo": true,
	"hyper": true, "im": true, "ipfs": true, "ipns": true, "irc": true,
	"ircs": true, "magnet": true, "mailto": true, "matrix": true, "mms": true,
	"news": true, "nntp": true, "openpgp4fpr": true, "sftp": true, "sip": true,
	"sms": true, "smsto": true, "ssb": true, "ssh": true, "tel": true,
	"urn": true, "webcal": true, "wtai": true, "xmpp": true,
}

func protocolHandlerSchemeOK(scheme string) bool {
	if len(scheme) == 0 || len(scheme) > 256 {
		return false
	}
	// ASCII lowercase (HTML "convert to ASCII lowercase").
	var b strings.Builder
	b.Grow(len(scheme))
	for i := 0; i < len(scheme); i++ {
		ch := scheme[i]
		if ch >= 'A' && ch <= 'Z' {
			ch += 'a' - 'A'
		}
		b.WriteByte(ch)
	}
	s := b.String()
	if protocolHandlerSafelist[s] {
		return true
	}
	if !strings.HasPrefix(s, "web+") || len(s) < 5 {
		return false
	}
	for i := 4; i < len(s); i++ {
		if s[i] < 'a' || s[i] > 'z' {
			return false
		}
	}
	return true
}

// validateProtocolHandler enforces HTML "normalize protocol handler
// parameters" for navigator.registerProtocolHandler and
// navigator.unregisterProtocolHandler. Ombrine registers no OS protocol
// handlers, so calls that pass validation return undefined.
func (w *Window) validateProtocolHandler(c *Call, method, scheme, rawURL string) {
	if !protocolHandlerSchemeOK(scheme) {
		c.DOMError("SecurityError", "Failed to execute '"+method+"' on 'Navigator': The scheme '"+clipErrArg(scheme)+"' doesn't belong to the scheme allowlist. Please prefix non-allowlisted schemes with the string 'web+'.")
	}
	if !strings.Contains(rawURL, "%s") {
		c.DOMError("SyntaxError", "Failed to execute '"+method+"' on 'Navigator': The url provided ('"+clipErrArg(rawURL)+"') does not contain '%s'.")
	}
	u, err := w.resolveURL(rawURL)
	if err != nil || u == nil {
		c.DOMError("SyntaxError", "Failed to execute '"+method+"' on 'Navigator': The url provided ('"+clipErrArg(rawURL)+"') is invalid.")
	}
	if s := strings.ToLower(u.Scheme); s != "http" && s != "https" {
		c.DOMError("SecurityError", "Failed to execute '"+method+"' on 'Navigator': The scheme of the url provided must be HTTP(S).")
	}
	if !origin.SameOriginURL(w.effOrigin(), u) {
		c.DOMError("SecurityError", "Failed to execute '"+method+"' on 'Navigator': Can only register custom handler in the document's origin.")
	}
}

func clipErrArg(s string) string {
	if len(s) <= 256 {
		return s
	}
	return s[:256] + "..."
}
