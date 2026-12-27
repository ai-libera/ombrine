package netload

import "strings"

// ClearSiteData is the parsed set of directives from a Clear-Site-Data
// HTTP response header (W3C Clear Site Data §3.1).
type ClearSiteData struct {
	Cache             bool
	Cookies           bool
	Storage           bool
	ExecutionContexts bool
}

// Empty reports whether no clearing directive was requested.
func (c ClearSiteData) Empty() bool {
	return !c.Cache && !c.Cookies && !c.Storage && !c.ExecutionContexts
}

const (
	maxClearSiteDataBytes  = 8192
	maxClearSiteDataTokens = 256
)

// ParseClearSiteData parses Clear-Site-Data response header values per
// W3C Clear Site Data §3.1 (quoted-string list; case-sensitive).
// Unquoted, unknown or malformed items are ignored; "*" selects every
// type. Input and token counts are strictly bounded.
func ParseClearSiteData(values []string) ClearSiteData {
	var out ClearSiteData
	budget := maxClearSiteDataBytes
	tokens := 0
	for i, v := range values {
		if i >= maxClearSiteDataTokens || budget <= 0 || tokens >= maxClearSiteDataTokens {
			break
		}
		if len(v) > budget {
			break
		}
		budget -= len(v)
		for i := 0; i < len(v) && tokens < maxClearSiteDataTokens; {
			// Skip leading HTTP whitespace and empty list items.
			for i < len(v) && (v[i] == ' ' || v[i] == '\t' || v[i] == ',') {
				i++
			}
			if i >= len(v) {
				break
			}
			tokens++
			if v[i] != '"' {
				// Unquoted item: skip until the next comma.
				for i < len(v) && v[i] != ',' {
					i++
				}
				continue
			}
			// Quoted string: read until unescaped closing quote.
			i++
			var sb strings.Builder
			closed := false
			for i < len(v) {
				ch := v[i]
				i++
				if ch == '\\' {
					if i >= len(v) {
						break
					}
					sb.WriteByte(v[i])
					i++
					continue
				}
				if ch == '"' {
					closed = true
					break
				}
				if sb.Len() < 64 {
					sb.WriteByte(ch)
				}
			}
			if !closed {
				break
			}
			// Trailing characters before comma must be HTTP whitespace only
			// (no parameters or stray tokens per W3C Clear Site Data).
			trailingOK := true
			for i < len(v) && v[i] != ',' {
				if v[i] != ' ' && v[i] != '\t' {
					trailingOK = false
				}
				i++
			}
			if !trailingOK {
				continue
			}
			switch sb.String() {
			case "cache":
				out.Cache = true
			case "cookies":
				out.Cookies = true
			case "storage":
				out.Storage = true
			case "executionContexts":
				out.ExecutionContexts = true
			case "*":
				return ClearSiteData{Cache: true, Cookies: true, Storage: true, ExecutionContexts: true}
			}
		}
	}
	return out
}
