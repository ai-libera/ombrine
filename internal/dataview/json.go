package dataview

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"unicode/utf8"
)

func JSON(ct string) bool {
	return ct == "application/json" || ct == "text/json" || strings.HasSuffix(ct, "+json") || ct == "application/x-ndjson" || ct == "application/jsonl"
}

type parser struct {
	*View
	src  string
	dec  *json.Decoder
	base int
}

func (v *View) json(lines bool) {
	src := strings.TrimPrefix(v.raw, "\xef\xbb\xbf")
	base := len(v.raw) - len(src)
	trimmed := strings.TrimLeft(src, " \r\n\t")
	for _, prefix := range []string{")]}'", "while(1);", "while (1);", "for(;;);"} {
		if strings.HasPrefix(trimmed, prefix) {
			v.issue = "xssi"
			return
		}
	}
	// Bound individual decoder tokens before Token allocates their decoded form.
	quoted, escape, start := false, false, 0
	for i := 0; i < len(src); i++ {
		c := src[i]
		if !quoted && strings.IndexByte(" \t\r\n,:[]{}", c) >= 0 {
			start = i + 1
			continue
		}
		if i-start >= maxField {
			v.issue = "limit"
			return
		}
		if escape {
			escape = false
		} else if c == '\\' && quoted {
			escape = true
		} else if c == '"' {
			quoted = !quoted
		}
	}
	if !utf8.ValidString(src) {
		for i, r := range src {
			if r == utf8.RuneError {
				_, n := utf8.DecodeRuneInString(src[i:])
				if n == 1 {
					v.fail(i + base)
					return
				}
			}
		}
	}
	var pretty bytes.Buffer
	parent := -1
	if lines {
		v.rows = append(v.rows, row{parent: -1, path: "$", label: "[]", value: src, open: true})
		parent = 0
	}
	for n := 0; ; {
		line, rest, more := src, "", false
		if lines {
			line, rest, more = strings.Cut(src, "\n")
		}
		if !lines || strings.TrimSpace(line) != "" {
			p := parser{v, line, json.NewDecoder(strings.NewReader(line)), base}
			p.dec.UseNumber()
			path := "$"
			if lines {
				path = "[" + strconv.Itoa(n) + "]"
			}
			level := 0
			if lines {
				level = 1
			}
			if !p.value(parent, path, "", level) {
				return
			}
			end := int(p.dec.InputOffset())
			if tail := strings.TrimLeft(line[end:], " \t\r\n"); tail != "" {
				v.fail(base + len(line) - len(tail))
				return
			}
			if n > 0 {
				pretty.WriteByte('\n')
			}
			if json.Indent(&pretty, []byte(strings.TrimRight(line, " \r\t\n")), "", "  ") != nil {
				v.fail(base)
				return
			}
			n++
		} else if !more && n == 0 {
			v.fail(base)
			return
		}
		if !more {
			break
		}
		base += len(line) + 1
		src = rest
	}
	v.pretty = pretty.String()
}

func (p *parser) token() (json.Token, int) {
	start := int(p.dec.InputOffset())
	for start < len(p.src) && strings.IndexByte(" \r\t\n,:", p.src[start]) >= 0 {
		start++
	}
	t, err := p.dec.Token()
	if err != nil {
		pos := int(p.dec.InputOffset())
		if e, ok := err.(*json.SyntaxError); ok && int(e.Offset) > pos {
			pos = int(e.Offset) - 1
		}
		if start >= len(p.src) {
			pos = len(p.src)
		}
		p.fail(p.base + pos)
	}
	return t, start
}

func (p *parser) value(parent int, path, key string, depth int) bool {
	i := len(p.rows)
	if depth >= maxDepth || i >= maxNodes || p.stop() {
		p.issue = "limit"
		return false
	}
	tok, start := p.token()
	if tok == nil && p.issue != "" {
		return false
	}
	label := p.src[start:int(p.dec.InputOffset())]
	delim, compound := tok.(json.Delim)
	if compound {
		if delim == '{' {
			label = "{}"
		} else if delim == '[' {
			label = "[]"
		} else {
			p.fail(p.base + start)
			return false
		}
	}
	if key != "" {
		label = key + ": " + label
	}
	p.rows = append(p.rows, row{label: label, parent: parent, path: path, depth: depth, open: depth < 2})
	if compound {
		seen := map[string]int{}
		for j := 0; p.dec.More(); j++ {
			duplicate := false
			k, part := "", "["+strconv.Itoa(j)+"]"
			if delim == '{' {
				t, s := p.token()
				name, ok := t.(string)
				if !ok {
					if p.issue == "" {
						p.fail(p.base + s)
					}
					return false
				}
				k = p.src[s:int(p.dec.InputOffset())]
				part = "[" + k + "]"
				if simple(name) {
					part = "." + name
				}
				// Keep lone surrogate escapes distinct from the replacement character.
				if strings.ContainsRune(name, utf8.RuneError) {
					name = "\xff" + k
				}
				if first, ok := seen[name]; ok {
					p.rows[first].warn = true
					duplicate = true
				} else {
					seen[name] = len(p.rows)
				}
			}
			child := len(p.rows)
			if !p.value(i, part, k, depth+1) {
				return false
			}
			if duplicate {
				p.rows[child].warn = true
			}
		}
		p.token()
		if p.issue != "" {
			return false
		}
	}
	p.rows[i].value = p.src[start:int(p.dec.InputOffset())]
	return true
}

func simple(s string) bool {
	if s == "" {
		return false
	}
	for i, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c == '$' || i > 0 && c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}
