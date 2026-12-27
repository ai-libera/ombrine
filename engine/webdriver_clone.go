package engine

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"

	"browser/dom"
	"browser/js"
	"browser/webapi"
)

const (
	driverMaxBytes  = 4 << 20
	driverMaxVisits = 200000
	driverMaxDepth  = 64
)

var errDriverLimit = errors.New("script result too large or deeply nested")
var errDriverClone = errors.New("cannot clone script result")

// A failed clone discards the whole result. Keep the traversal state on
// the page loop so no exception or object escapes its runtime.
type driverResult struct {
	*driverClone
	rt        *js.Runtime
	ctx       context.Context
	b         strings.Builder
	path      []*js.Object
	remaining int
}

func (s *driverResult) write(text string) {
	if s.err != nil {
		return
	}
	if len(text) > driverMaxBytes-s.b.Len() {
		s.err = errDriverLimit
		return
	}
	s.b.WriteString(text)
}

// Reserve children before descending so pending sibling keys also count
// against the visit budget.
func (s *driverResult) reserve(n int) bool {
	if n < 0 || n > s.remaining {
		s.err = errDriverLimit
		return false
	}
	s.remaining -= n
	return true
}

func (s *driverResult) value(v js.Value) {
	if s.err != nil {
		return
	}
	if s.ctx.Err() != nil {
		s.err = s.ctx.Err()
		return
	}
	switch {
	case v.IsUndefined(), v.IsNull():
		s.write("null")
	case v.IsBool():
		s.write(strconv.FormatBool(v.BoolValue()))
	case v.IsNumber():
		f := v.Float()
		if math.IsInf(f, 0) || math.IsNaN(f) {
			s.write("null")
		} else {
			s.write(strconv.FormatFloat(f, 'g', -1, 64))
		}
	case v.IsString():
		if v.StringBytes() > driverMaxBytes-s.b.Len() {
			s.err = errDriverLimit
			return
		}
		s.write(agentJSONQuote(v.StringValue()))
	case v.IsObject():
		s.object(v)
	default:
		s.err = errDriverClone
	}
}

func (s *driverResult) object(v js.Value) {
	o := v.Object()
	if n, _ := o.Host().(*dom.Node); n != nil && n.Type == dom.ElementNode {
		s.write(s.element(n))
		return
	}
	if len(s.path) >= driverMaxDepth {
		s.err = errDriverLimit
		return
	}
	for _, ancestor := range s.path {
		if ancestor == o {
			s.err = errors.New("cyclic script result")
			return
		}
	}
	s.path = append(s.path, o)
	defer func() { s.path = s.path[:len(s.path)-1] }()

	if _, own, err := o.GetOwnProperty(s.rt, js.StrKey("toJSON")); err != nil {
		s.err = errDriverClone
		return
	} else if own {
		fn, err := o.Get(s.rt, "toJSON")
		if err != nil {
			s.err = errDriverClone
			return
		}
		if fn.IsCallable() {
			x, err := s.rt.Call(fn, v)
			if err != nil {
				s.err = errDriverClone
				return
			}
			if s.reserve(1) {
				s.value(x)
			}
			return
		}
	}
	array, err := s.rt.IsArrayValue(v)
	if err != nil {
		s.err = errDriverClone
		return
	}
	if array || o.IsArguments() || webapi.IsWebDriverCollection(o) {
		s.collection(o)
		return
	}
	keys, err := o.EnumerableOwnKeys(s.rt)
	if err != nil {
		s.err = errDriverClone
		return
	}
	if !s.reserve(len(keys)) {
		return
	}
	s.write("{")
	for i, k := range keys {
		if i > 0 {
			s.write(",")
		}
		if k.ByteLen() > driverMaxBytes-s.b.Len() {
			s.err = errDriverLimit
			return
		}
		s.write(agentJSONQuote(k.String()))
		s.write(":")
		if s.err != nil {
			return
		}
		x, err := o.GetKey(s.rt, k)
		if err != nil {
			s.err = errDriverClone
			return
		}
		s.value(x)
		if s.err != nil {
			return
		}
	}
	s.write("}")
}

func (s *driverResult) collection(o *js.Object) {
	length, err := o.Get(s.rt, "length")
	if err != nil || !length.IsNumber() {
		s.err = errDriverClone
		return
	}
	n := length.Float()
	if n < 0 || n > float64(s.remaining) || n != math.Trunc(n) {
		s.err = errDriverLimit
		return
	}
	s.remaining -= int(n)
	s.write("[")
	for i := 0; i < int(n) && s.err == nil; i++ {
		if i > 0 {
			s.write(",")
		}
		x, err := o.Index(s.rt, i)
		if err != nil {
			s.err = errDriverClone
			return
		}
		s.value(x)
	}
	s.write("]")
}
