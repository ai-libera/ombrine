package webapi

import (
	"bytes"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"browser/profile/idb"
)

const (
	idbInspectBytes = 32 << 10 // one encoded value
	idbInspectText  = 1024
	idbInspectDepth = 16
	idbInspectNodes = 256
)

// InspectIDBValue renders one stored structured clone as display text
// without a Window, a realm or any JS values. Do not materialize sparse
// arrays or binary objects, execute getters, or return partial output.
func InspectIDBValue(b []byte) (string, bool) {
	if len(b) > idbInspectBytes || !bytes.HasPrefix(b, []byte(svMagic)) {
		return "", false
	}
	d := svDecoder{b: b, i: len(svMagic), inspect: true}
	v := d.value(0)
	var p idbPreview
	if d.err != nil || d.i != len(b) || !p.value(v, 0) {
		return "", false
	}
	return p.text.String(), true
}

// InspectIDBKey returns bounded text for a non-binary primary key.
func InspectIDBKey(k idb.Key) (string, bool) {
	var p idbPreview
	if !p.key(k, 0) {
		return "", false
	}
	return p.text.String(), true
}

type idbPreview struct {
	text  strings.Builder
	nodes int
}

func (p *idbPreview) add(s string) bool {
	if len(s) > idbInspectText-p.text.Len() {
		return false
	}
	p.text.WriteString(s)
	return true
}

func (p *idbPreview) quote(s string) bool {
	return len(s) <= idbInspectText && utf8.ValidString(s) && p.add(strconv.Quote(s))
}

func (p *idbPreview) number(n float64) bool {
	switch {
	case math.IsInf(n, 1):
		return p.add("Infinity")
	case math.IsInf(n, -1):
		return p.add("-Infinity")
	}
	return p.add(strconv.FormatFloat(n, 'g', -1, 64))
}

func (p *idbPreview) key(k idb.Key, depth int) bool {
	p.nodes++
	if p.nodes > idbInspectNodes || depth > idbInspectDepth {
		return false
	}
	switch k.Type {
	case idb.KeyNumber:
		return !math.IsNaN(k.Num) && p.number(k.Num)
	case idb.KeyDate:
		return !math.IsNaN(k.Num) && p.add("Date(") && p.number(k.Num) && p.add(")")
	case idb.KeyString:
		return len(k.Str) <= idbInspectText && p.quote(idb.WTF8FromUTF16(k.Str))
	case idb.KeyArray:
		if len(k.Arr) > idbInspectNodes || !p.add("[") {
			return false
		}
		for i, item := range k.Arr {
			if i != 0 && !p.add(", ") || !p.key(item, depth+1) {
				return false
			}
		}
		return p.add("]")
	}
	return false
}

// Bound expansion separately from decoding. A reference can point to
// itself or share the same subgraph many times.
func (p *idbPreview) value(v *sval, depth int) bool {
	p.nodes++
	if v == nil || p.nodes > idbInspectNodes || depth > idbInspectDepth {
		return false
	}
	var open, close string
	switch v.kind {
	case svUndefined:
		return p.add("undefined")
	case svNull:
		return p.add("null")
	case svBool:
		return p.add(strconv.FormatBool(v.b))
	case svNumber:
		return p.number(v.f)
	case svBigInt:
		return p.add(v.s) && p.add("n")
	case svString:
		return p.quote(v.s)
	case svDate:
		return p.add("Date(") && p.number(v.f) && p.add(")")
	case svRegExp:
		return p.add("RegExp(") && p.quote(v.s) && p.add(", ") && p.quote(v.s2) && p.add(")")
	case svArray:
		if v.length != len(v.vals) {
			return false
		}
		open, close = "[", "]"
	case svObject:
		open, close = "{", "}"
	case svMap:
		open, close = "Map {", "}"
	case svSet:
		open, close = "Set {", "}"
	default:
		return false
	}
	if !p.add(open) {
		return false
	}
	for i, item := range v.vals {
		if i != 0 {
			sep := ", "
			if v.kind == svMap && i%2 == 1 {
				sep = " => "
			}
			if !p.add(sep) {
				return false
			}
		}
		if v.kind == svArray && v.keys[i] != strconv.Itoa(i) {
			return false
		}
		if v.kind == svObject && (!p.quote(v.keys[i]) || !p.add(": ")) {
			return false
		}
		if !p.value(item, depth+1) {
			return false
		}
	}
	return p.add(close)
}
