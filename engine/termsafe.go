package engine

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// TerminalUTF8 reports whether the locale in the environment (the first
// of LC_ALL, LC_CTYPE, LANG that is set, as setlocale does) uses UTF-8.
// An unset locale is the C locale, which is not UTF-8. A terminal in a
// non-UTF-8 locale may take the UTF-8 continuation bytes 0x80-0x9F for C1
// control codes (0x9B CSI, 0x9D OSC), so callers write ASCII only there.
func TerminalUTF8(getenv func(string) string) bool {
	for _, k := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		if v := getenv(k); v != "" {
			v = strings.ToLower(v)
			return strings.Contains(v, "utf-8") || strings.Contains(v, "utf8")
		}
	}
	return false
}

// terminalASCII: the process's terminal is not UTF-8 (Windows consoles
// are: platform/term switches them to UTF-8).
var terminalASCII = sync.OnceValue(func() bool {
	return runtime.GOOS != "windows" && !TerminalUTF8(os.Getenv)
})

// TerminalSafe escapes page-controlled text (console messages, dialog
// text) before it is written to a terminal: C0 controls other than
// newline and tab, DEL, C1 controls, and bidirectional formatting
// characters are shown as \xNN / \u{NNNN}, and invalid UTF-8 becomes
// U+FFFD. Escape sequences (OSC 52 clipboard writes, title changes,
// cursor movement), carriage returns that overwrite a line and
// Trojan-Source style reordering therefore cannot reach the terminal.
// When the locale is not UTF-8 (TerminalUTF8), every non-ASCII character
// is escaped as \u{NNNN} too. The result is at most about 10x the input
// size.
func TerminalSafe(s string) string { return terminalSafe(s, terminalASCII()) }

func terminalSafe(s string, ascii bool) string {
	clean := true
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 && c != '\n' && c != '\t' || c == 0x7f || c >= 0x80 {
			clean = false
			break
		}
	}
	if clean {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 16)
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		switch {
		case r == utf8.RuneError && size <= 1:
			if ascii {
				b.WriteByte('?')
			} else {
				b.WriteRune('\uFFFD')
			}
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\x%02x`, r)
		case r >= 0x80 && r <= 0x9f, isBidiControl(r), ascii && r >= 0x80,
			r == 0x2028 || r == 0x2029 || unicode.Is(unicode.Cf, r): // line separators, zero-width and tag characters (as vt.SafeRune)
			fmt.Fprintf(&b, `\u{%04x}`, r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// isBidiControl reports Unicode bidirectional formatting characters.
func isBidiControl(r rune) bool {
	switch {
	case r == 0x061c, r == 0x200e, r == 0x200f:
		return true
	case r >= 0x202a && r <= 0x202e:
		return true
	case r >= 0x2066 && r <= 0x2069:
		return true
	}
	return false
}

const maxDiagnosticLen = 4096

// RedactDiagnostic strips URL credentials (scheme://user:pass@host),
// sensitive HTTP credential header values (Authorization,
// Proxy-Authorization, Cookie, Set-Cookie), caps the length and escapes
// terminal control characters before writing diagnostics to stderr/logs
// (RES-04).
func RedactDiagnostic(s string) string {
	if len(s) > maxDiagnosticLen {
		s = s[:maxDiagnosticLen] + "...(truncated)"
	}
	s = redactURLUserinfo(s)
	s = redactSensitiveHeaders(s)
	return TerminalSafe(s)
}

func redactURLUserinfo(s string) string {
	if !strings.Contains(s, "://") || !strings.Contains(s, "@") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	i := 0
	for i < len(s) {
		idx := strings.Index(s[i:], "://")
		if idx < 0 {
			b.WriteString(s[i:])
			break
		}
		authStart := i + idx + 3
		// Scan authority up to delimiter (/, ?, #, whitespace, quotes, brackets).
		end := authStart
		atPos := -1
		for end < len(s) {
			c := s[end]
			if c == '/' || c == '?' || c == '#' || c <= ' ' || c == '"' || c == '\'' || c == '>' || c == ')' || c == ']' {
				break
			}
			if c == '@' {
				atPos = end
			}
			end++
		}
		if atPos > authStart {
			b.WriteString(s[i:authStart])
			b.WriteString("REDACTED@")
			i = atPos + 1
		} else {
			b.WriteString(s[i:authStart])
			i = authStart
		}
	}
	return b.String()
}

var sensitiveHeaderPrefixes = []string{
	"authorization:",
	"proxy-authorization:",
	"cookie:",
	"set-cookie:",
}

func redactSensitiveHeaders(s string) string {
	lower := strings.ToLower(s)
	found := false
	for _, p := range sensitiveHeaderPrefixes {
		if strings.Contains(lower, p) {
			found = true
			break
		}
	}
	if !found {
		return s
	}
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		ll := strings.ToLower(strings.TrimLeft(line, " \t"))
		for _, p := range sensitiveHeaderPrefixes {
			if strings.HasPrefix(ll, p) {
				if col := strings.IndexByte(line, ':'); col >= 0 {
					lines[i] = line[:col+1] + " [REDACTED]"
				}
				break
			}
		}
	}
	return strings.Join(lines, "\n")
}
