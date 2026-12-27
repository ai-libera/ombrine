package engine

import (
	"sort"
	"strings"
	"unicode/utf8"

	"browser/js/syntax"
)

// Pretty printing is an explicit, inspector-only view of a complete script.
// Only insert newlines and indentation between tokens. The lexer provides
// byte boundaries, never replacement text. The original source and its
// execution identity remain the only inputs to the interpreter.
const (
	inspectPrettyBytes  = 256 << 10
	inspectPrettyTokens = 32768
	inspectPrettyLines  = 16384
	inspectPrettyDepth  = 64
)

type inspectPrettyView struct {
	text string
	rows []inspectPrettyRow
}

// A formatted line is a contiguous slice of one generated line, with
// optional indentation added at the beginning. All positions are one-based
// UTF-16 locations except indent, which counts inserted ASCII spaces.
type inspectPrettyRow struct {
	line, column, indent int
	start                int // byte offset in the formatted text
}

// Keep a paused frame cheap to display, even near the end of a bundle.
func (v *inspectPrettyView) rowText(line int) string {
	if line < 1 || line > len(v.rows) {
		return ""
	}
	end := len(v.text)
	if line < len(v.rows) {
		end = v.rows[line].start
	}
	return strings.TrimRight(v.text[v.rows[line-1].start:end], "\r\n\u2028\u2029")
}

func (v *inspectPrettyView) generated(line, column int) (int, int) {
	if line < 1 || line > len(v.rows) {
		return 0, 0
	}
	r := v.rows[line-1]
	return r.line, r.column + max(0, column-1-r.indent)
}

func (v *inspectPrettyView) display(line, column int) (int, int) {
	column = max(column, 1)
	i := sort.Search(len(v.rows), func(i int) bool {
		r := v.rows[i]
		return r.line > line || r.line == line && r.column > column
	})
	if i == 0 || v.rows[i-1].line != line {
		return 0, 0
	}
	r := v.rows[i-1]
	return i, column - r.column + 1 + r.indent
}

func (v *inspectPrettyView) shared(line int) bool {
	if line < 1 || line > len(v.rows) {
		return false
	}
	i := line - 1
	return i > 0 && v.rows[i-1].line == v.rows[i].line ||
		i+1 < len(v.rows) && v.rows[i+1].line == v.rows[i].line
}

// The parser normally decides whether a slash opens a regexp. Only
// rescan after unambiguous expression prefixes. For example, after a
// closing parenthesis it could follow an if-test or a call. Keep the
// unmodified display in such cases.
func inspectPrettySlash(lex *syntax.Lexer, before syntax.Punct, prev, tok syntax.Token) (syntax.Token, bool) {
	// A line break can terminate a labelled break or an import, where
	// the same token pair elsewhere would have meant division.
	if tok.NewlineBefore && prev.Type != syntax.TEOF {
		return tok, false
	}
	switch prev.Type {
	case syntax.TEOF:
		return lex.RescanRegExp(tok), true
	case syntax.TTemplate:
		if !prev.TemplateEnd {
			return lex.RescanRegExp(tok), true
		}
		return tok, true
	case syntax.TName:
		if before == syntax.PDot || before == syntax.POptChain {
			return tok, true // e.g. value.return / 2
		}
		switch prev.Kw {
		case syntax.KwNone, syntax.KwThis, syntax.KwTrue, syntax.KwFalse, syntax.KwNull:
			return tok, true
		case syntax.KwReturn, syntax.KwThrow, syntax.KwCase, syntax.KwTypeof, syntax.KwDelete, syntax.KwVoid:
			return lex.RescanRegExp(tok), true
		}
	case syntax.TPrivateName, syntax.TNumber, syntax.TBigInt, syntax.TString, syntax.TRegExp:
		return tok, true
	case syntax.TPunct:
		switch prev.P {
		case syntax.PRBrack:
			return tok, true
		case syntax.PLBrace, syntax.PLBrack, syntax.PLParen, syntax.PComma, syntax.PSemi,
			syntax.PColon, syntax.PAssign, syntax.PArrow, syntax.PQuestion, syntax.PNot,
			syntax.PAndAnd, syntax.POrOr, syntax.PNullish:
			return lex.RescanRegExp(tok), true
		}
	}
	return tok, false
}

func inspectPrettyBreak(prev, tok syntax.Token, parent syntax.Punct) bool {
	if tok.NewlineBefore || prev.Type == syntax.TEOF {
		return false
	}
	switch {
	case tok.P == syntax.PRBrace:
		return prev.P != syntax.PLBrace
	case prev.P == syntax.PLBrace:
		return true
	case prev.P == syntax.PSemi:
		// Leave the two separators of a for-loop header in place.
		return parent == syntax.PNone || parent == syntax.PLBrace
	case prev.P == syntax.PRBrace && tok.Type == syntax.TName:
		switch tok.Kw {
		case syntax.KwCatch, syntax.KwFinally, syntax.KwElse, syntax.KwWhile:
			return false
		}
		return true
	}
	return false
}

func inspectPrettySource(text string) (result *inspectPrettyView) {
	if text == "" || len(text) > inspectPrettyBytes || !utf8.ValidString(text) ||
		strings.Contains(text, "<!--") || strings.Contains(text, "-->") {
		return nil
	}
	// Lexing a decimal BigInt converts it to binary and back. The
	// interpreter's literal limit is too large for a display operation.
	if strings.Contains(text, "n") {
		for i, start := 0, 0; i < len(text); i++ {
			b := text[i]
			if b == 'n' && i-start > 4096 {
				return nil
			}
			if b != '_' && (b < '0' || b > '9') {
				start = i + 1
			}
		}
	}
	// The syntax lexer reports bad input by panicking with *syntax.Error.
	// Never return a partial display, even if an error occurs at EOF.
	defer func() {
		if fault := recover(); fault != nil {
			if _, ok := fault.(*syntax.Error); !ok {
				panic(fault)
			}
			result = nil
		}
	}()

	var out strings.Builder
	rows := []inspectPrettyRow{{line: 1, column: 1}}
	from, line, column := 0, 1, 1
	// Copy every original byte once, including comments and whitespace
	// skipped by the lexer. Index existing line breaks in the same pass.
	copyTo := func(end int) bool {
		part := text[from:end]
		last := 0
		for start := range inspectSourceSpans(part) {
			if start != 0 {
				if len(rows) == inspectPrettyLines {
					return false
				}
				line, column, last = line+1, 1, start
				rows = append(rows, inspectPrettyRow{line: line, column: column, start: out.Len() + start})
			}
		}
		column += byteToUTF16(part[last:], len(part)-last)
		out.WriteString(part)
		from = end
		return out.Len() <= inspectSourceBytes
	}

	lex := syntax.NewLexer(syntax.NewSource("", text))
	var prev syntax.Token
	var before syntax.Punct
	var stack []syntax.Punct
	templates, depth := 0, 0
	for i := 0; i < inspectPrettyTokens; i++ {
		tok := lex.Next()
		if tok.Type == syntax.TEOF {
			if len(stack) != 0 || !copyTo(len(text)) || out.Len() == len(text) {
				return nil
			}
			return &inspectPrettyView{text: out.String(), rows: rows}
		}
		if tok.P == syntax.PSlash || tok.P == syntax.PDivAssign {
			var ok bool
			if tok, ok = inspectPrettySlash(lex, before, prev, tok); !ok {
				return nil
			}
		}
		parent := syntax.PNone
		if len(stack) > 0 {
			parent = stack[len(stack)-1]
		}
		// A PNone entry represents a template substitution. Keep the
		// entire template verbatim, including nested expressions.
		if templates == 0 && inspectPrettyBreak(prev, tok, parent) {
			if !copyTo(tok.Pos) || len(rows) == inspectPrettyLines {
				return nil
			}
			indent := depth
			if tok.P == syntax.PRBrace {
				indent--
			}
			indent = min(max(indent, 0), 16) * 2
			out.WriteByte('\n')
			out.WriteString(strings.Repeat(" ", indent))
			rows = append(rows, inspectPrettyRow{line: line, column: column, indent: indent, start: out.Len() - indent})
		}
		switch {
		case tok.Type == syntax.TTemplate && !tok.TemplateEnd:
			stack = append(stack, syntax.PNone)
			templates++
		case tok.P == syntax.PRBrace && parent == syntax.PNone && templates > 0:
			tok = lex.ContinueTemplate(tok)
			if tok.TemplateEnd {
				stack = stack[:len(stack)-1]
				templates--
			}
		case tok.P == syntax.PLParen || tok.P == syntax.PLBrack || tok.P == syntax.PLBrace:
			stack = append(stack, tok.P)
			if tok.P == syntax.PLBrace {
				depth++
			}
		case tok.P == syntax.PRParen || tok.P == syntax.PRBrack || tok.P == syntax.PRBrace:
			if len(stack) == 0 || tok.P == syntax.PRParen && parent != syntax.PLParen ||
				tok.P == syntax.PRBrack && parent != syntax.PLBrack || tok.P == syntax.PRBrace && parent != syntax.PLBrace {
				return nil
			}
			stack = stack[:len(stack)-1]
			if tok.P == syntax.PRBrace {
				depth--
			}
		}
		if len(stack) > inspectPrettyDepth {
			return nil
		}
		before, prev = prev.P, tok
	}
	return nil
}
