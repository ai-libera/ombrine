// Package textview builds bounded, script-free document previews.
package textview

import (
	"html"
	"strings"
)

const (
	MaxBytes = 128 << 10
	maxLines = 2000
	maxRuns  = 3000
	maxLine  = 4096
)

var escape = html.EscapeString

func language(name string) string {
	switch strings.ToLower(strings.TrimPrefix(name, ".")) {
	case "diff", "patch", "x-diff", "x-patch":
		return "diff"
	case "py", "python", "rb", "ruby", "sh", "bash", "zsh", "yaml", "yml", "toml", "ini", "pl", "r":
		return "hash"
	case "html", "htm", "xml", "svg", "xhtml":
		return "markup"
	case "sql":
		return "sql"
	case "go", "golang", "c", "cc", "cpp", "h", "hpp", "cs", "java", "swift", "kt", "kts", "js", "jsx", "ts", "tsx", "mjs", "javascript", "typescript", "rs", "rust", "css", "json", "php", "scala", "dart":
		return "code"
	}
	return ""
}

func word(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
}

func keyword(s string) bool {
	switch s {
	case "package", "import", "from", "func", "fn", "def", "struct", "type", "interface", "map", "range", "go", "chan", "defer", "var", "let", "const", "class", "enum", "impl", "use", "pub", "public", "private", "static", "void", "int", "string", "bool", "float", "double", "char", "long", "new", "return", "break", "continue", "if", "else", "elif", "then", "fi", "for", "in", "while", "do", "done", "switch", "case", "match", "default", "true", "false", "null", "nil", "None", "True", "False", "try", "catch", "throw", "except", "async", "await", "function", "export", "extends", "val", "fun", "end", "require", "select", "where", "join", "insert", "into", "update", "delete", "create", "table", "group", "order", "by", "as", "and", "or", "not":
		return true
	}
	return false
}

type renderer struct {
	strings.Builder
	runs   int
	images int
}

// line never scans beyond one line. Unstyled tails stay one text node.
func (r *renderer) line(s, lang string) {
	if lang == "" || len(s) > maxLine || r.runs >= maxRuns {
		r.WriteString(escape(s))
		return
	}
	if lang == "diff" {
		class := ""
		switch {
		case strings.HasPrefix(s, "@@"), strings.HasPrefix(s, "diff "), strings.HasPrefix(s, "+++ "), strings.HasPrefix(s, "--- "):
			class = "kw"
		case strings.HasPrefix(s, "+"):
			class = "add"
		case strings.HasPrefix(s, "-"):
			class = "del"
		}
		r.token(s, class)
		return
	}
	start := 0
	for i := 0; i < len(s) && r.runs < maxRuns; {
		j := i + 1
		class := ""
		c := s[i]
		switch {
		case lang == "hash" && c == '#', lang == "sql" && strings.HasPrefix(s[i:], "--"), lang == "code" && strings.HasPrefix(s[i:], "//"):
			j = len(s)
			class = "comment"
		case c == '"' || c == '\'' || c == '`':
			for j < len(s) {
				b := s[j]
				j++
				if b == c {
					break
				}
				if b == '\\' && j < len(s) {
					j++
				}
			}
			class = "str"
		case lang == "markup" && c == '<':
			for j < len(s) && s[j] != '>' {
				j++
			}
			if j < len(s) {
				j++
			}
			class = "kw"
		case word(c):
			for j < len(s) && word(s[j]) {
				j++
			}
			w := s[i:j]
			if lang == "sql" {
				w = strings.ToLower(w)
			}
			if c >= '0' && c <= '9' {
				class = "num"
			} else if keyword(w) {
				class = "kw"
			}
		}
		if class != "" {
			r.WriteString(escape(s[start:i]))
			r.token(s[i:j], class)
			start = j
		}
		i = j
	}
	r.WriteString(escape(s[start:]))
}

func (r *renderer) token(s, class string) {
	if class == "" {
		r.WriteString(escape(s))
		return
	}
	r.runs++
	r.WriteString(`<span class="` + class + `">` + escape(s) + `</span>`)
}
