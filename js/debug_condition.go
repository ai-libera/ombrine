package js

import (
	"math"
	"strings"
	"unicode/utf8"

	"browser/js/syntax"
)

const maxDebugCondition = 256

// A condition is data only. Keep neither the syntax tree nor any runtime
// value. No variable lookup through dynamic objects, evaluation, implicit
// conversion, or property access is needed to test it.
type debugCondition struct {
	name, op string
	kind     Kind
	num      float64
	str      string
}

// ValidDebugCondition accepts an empty condition, name, !name, strict
// equality/inequality against a primitive literal (including undefined),
// or numeric comparisons (<, <=, >, >=). Missing and uninitialized
// bindings do not match. Conditions are limited to 256 bytes.
func ValidDebugCondition(text string) bool {
	_, ok := parseDebugCondition(text)
	return ok
}

func parseDebugCondition(text string) (debugCondition, bool) {
	var c debugCondition
	if len(text) > maxDebugCondition || !utf8.ValidString(text) {
		return c, false
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return c, true
	}
	// Reuse the language's handling of Unicode and escapes, accepting
	// only the exact forms below. Parse once when the set is installed.
	prog, err := syntax.ParseScript(syntax.NewSource("", text), syntax.ParseOptions{Strict: true})
	if err != nil || len(prog.Body) != 1 {
		return c, false
	}
	stmt, ok := prog.Body[0].(*syntax.ExprStmt)
	if !ok {
		return c, false
	}
	target := stmt.X
	switch x := stmt.X.(type) {
	case *syntax.UnaryExpr:
		if x.Op != "!" {
			return c, false
		}
		c.op, target = x.Op, x.X
	case *syntax.BinaryExpr:
		c.op, target = x.Op, x.L
		switch r := x.R.(type) {
		case *syntax.Identifier:
			if r.Name != "undefined" {
				return c, false
			}
			c.kind = KindUndefined
		case *syntax.NullLiteral:
			c.kind = KindNull
		case *syntax.BooleanLiteral:
			c.kind = KindBool
			if r.Value {
				c.num = 1
			}
		case *syntax.NumberLiteral:
			c.kind, c.num = KindNumber, r.Value
		case *syntax.UnaryExpr:
			n, ok := r.X.(*syntax.NumberLiteral)
			if !ok || (r.Op != "+" && r.Op != "-") {
				return c, false
			}
			c.kind, c.num = KindNumber, n.Value
			if r.Op == "-" {
				c.num = -c.num
			}
		case *syntax.StringLiteral:
			c.kind, c.str = KindString, r.Value
		default:
			return c, false
		}
		switch c.op {
		case "===", "!==":
		case "<", "<=", ">", ">=":
			if c.kind != KindNumber {
				return c, false
			}
		default:
			return c, false
		}
	}
	id, ok := target.(*syntax.Identifier)
	if !ok || len(id.Name) > 128 || math.IsInf(c.num, 0) {
		return c, false
	}
	c.name = id.Name
	return c, true
}

func (c debugCondition) matches(vm *vm, f *frame, pc int) bool {
	if c.name == "" {
		return true
	}
	// Walk in exactly the same order as the inspector, so a nearer
	// uninitialized (TDZ) binding masks an outer value.
	var match bool
	vm.debugBindings(f, pc, func(name string, v Value) bool {
		if name != c.name {
			return true
		}
		match = c.test(v)
		return false
	})
	return match
}

func (c debugCondition) test(v Value) bool {
	if v.kind >= kindEmpty {
		return false
	}
	switch c.op {
	case "":
		return toBoolean(v)
	case "!":
		return !toBoolean(v)
	case "<":
		return v.kind == KindNumber && v.num < c.num
	case "<=":
		return v.kind == KindNumber && v.num <= c.num
	case ">":
		return v.kind == KindNumber && v.num > c.num
	case ">=":
		return v.kind == KindNumber && v.num >= c.num
	}
	equal := v.kind == c.kind
	if equal {
		switch v.kind {
		case KindNumber, KindBool:
			equal = v.num == c.num
		case KindString:
			// A string with more UTF-16 units than the literal's
			// byte length cannot match. Avoid flattening large ropes.
			equal = v.str().Len() <= len(c.str) && v.str().flat() == c.str
		}
	}
	return equal == (c.op == "===")
}
