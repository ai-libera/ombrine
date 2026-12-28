package js

import (
	"hash/maphash"
	"strings"
	"sync/atomic"
	"unsafe"

	"browser/js/internal/wtf8"
)

// MaxStringLength is the maximum length of a JS string in UTF-16 code units.
const MaxStringLength = 1 << 28

// String is an immutable JavaScript string with UTF-16 semantics. It is
// stored as canonical WTF-8 (ASCII fast path) with a lazily computed UTF-16
// view for non-ASCII strings, or as a rope (concatenation tree) that is
// flattened on demand. A non-ASCII string made from UTF-16 code units
// (substrings of non-ASCII strings, fromCharCode, case mapping, ...) keeps
// only the units until something needs its WTF-8 form: its left field is
// unitsLeaf, so like a rope it is not flat (left != nil) and flat()
// builds the bytes. Slicing text read from the DOM (innerHTML, textContent
// of a non-English page) then copies or shares units instead of converting
// every piece back to WTF-8.
//
// A flat string made by concatenation may live at the start of an append
// buffer (buf): then s += t appends t in place when s still ends where
// the buffer's claimed bytes end, so building a string piece by piece
// costs one small allocation per step plus amortized copying, instead of
// a rope node per step. Bytes of a buffer are written once, before any
// string covers them, so strings stay immutable.
// Hot fields (s, left, n, nb, u, hash, ascii) occupy the first 64-byte
// cache line so flat ASCII charCodeAt/length/equality/hash checks touch
// a single cache line.
type jsString struct {
	s     string
	left  *jsString
	n     int           // length in UTF-16 code units
	nb    int           // length in bytes (WTF-8)
	u     *uint16       // UTF-16 view (n units), lazily computed; see units()
	hash  atomic.Uint32 // lazily computed non-zero hash of flat(); 0 = uncomputed
	ascii bool
	right *jsString
	buf   *strBuf     // s is a prefix of buf.b (flat strings only)
	bk    *strBacking // arrays s.s / s.u point into, when shared (see Substring)
}

var strHashSeed = maphash.MakeSeed()

// hashCode returns a non-zero hash of the string's canonical WTF-8 form,
// computed lazily and cached.
func (s *jsString) hashCode() uint32 {
	if h := s.hash.Load(); h != 0 {
		return h
	}
	return s.computeHash()
}

func (s *jsString) computeHash() uint32 {
	h64 := maphash.String(strHashSeed, s.flat())
	h := uint32(h64 ^ (h64 >> 32))
	if h == 0 {
		h = 1
	}
	s.hash.Store(h)
	return h
}

// strBuf is an append buffer shared by the strings that are prefixes of
// it. used counts the bytes claimed by strings (claimed with a CAS, so
// strings shared between goroutines stay safe); b never grows.
type strBuf struct {
	used atomic.Int64
	b    []byte
}

// strBacking records the whole arrays a substring's data lives in when
// it shares them with the string it was cut from, so that the memory
// walker charges each array whole, once per Runtime, while any sharer
// keeps it alive (memacct.go walkString). b is the byte array s.s points
// into and u the unit array s.u points into; nil means the string's own
// data (len(s.s) bytes, n units).
type strBacking struct {
	b []byte
	u []uint16
}

// A substring shares its parent's arrays only if it covers at least
// 1/subShareRatio of them and at least subShareMin bytes (units for
// non-ASCII strings); smaller ones are copied, so a short piece never
// pins a large array (and the charge for a shared array stays within
// subShareRatio times the sharers' own sizes).
const (
	subShareRatio = 8
	subShareMin   = 64
)

// byteBacking returns the whole byte array s.s lies in (s is flat).
func (s *jsString) byteBacking() []byte {
	switch {
	case s.bk != nil && s.bk.b != nil:
		return s.bk.b
	case s.buf != nil:
		return s.buf.b
	}
	return unsafe.Slice(unsafe.StringData(s.s), len(s.s))
}

// unitBacking returns the whole array s.u lies in, or nil.
func (s *jsString) unitBacking() []uint16 {
	switch {
	case s.u == nil:
		return nil
	case s.bk != nil && s.bk.u != nil:
		return s.bk.u
	}
	return unsafe.Slice(s.u, s.n)
}

// sharedBacking returns a backing record for (b, u), reusing s's when it
// describes the same arrays (s's own record may be replaced: both
// describe arrays s lies in).
func (s *jsString) sharedBacking(b []byte, u []uint16) *strBacking {
	if x := s.bk; x != nil && sameBytes(x.b, b) && sameUnits(x.u, u) {
		return x
	}
	x := &strBacking{b: b, u: u}
	if s.left == nil {
		s.bk = x
	}
	return x
}

func sameBytes(a, b []byte) bool {
	return len(a) == len(b) && unsafe.SliceData(a) == unsafe.SliceData(b)
}

func sameUnits(a, b []uint16) bool {
	return len(a) == len(b) && unsafe.SliceData(a) == unsafe.SliceData(b)
}

// strBufStart is the largest unbuffered left operand that s + t copies
// into a new append buffer, and the largest right operand appended to a
// buffer (larger ones make rope nodes instead).
const strBufStart = 4096

var (
	emptyString = &jsString{ascii: true}
	strCache    = func() (c [128]*jsString) {
		for i := range c {
			c[i] = &jsString{s: string(rune(i)), n: 1, nb: 1, ascii: true}
		}
		return
	}()
)

func newFlatString(s string) *jsString {
	if len(s) == 0 {
		return emptyString
	}
	if len(s) == 1 && s[0] < 0x80 {
		return strCache[s[0]]
	}
	if wtf8.IsASCII(s) {
		return &jsString{s: s, n: len(s), nb: len(s), ascii: true}
	}
	return &jsString{s: s, n: wtf8.Len16(s), nb: len(s)}
}

func newStringFromGo(s string) *jsString { return newFlatString(wtf8.FromGo(s)) }

// unitsLeaf is the left field of a string held as UTF-16 code units only
// (see jsString).
var unitsLeaf = &jsString{ascii: true}

// newStringFromUnits returns the string of units u, which the caller
// hands over (it must not change them afterwards).
func newStringFromUnits(u []uint16) *jsString {
	if len(u) == 0 {
		return emptyString
	}
	if len(u) == 1 && u[0] < 0x80 {
		return strCache[u[0]]
	}
	nb, ascii := wtf8LenOfUnits(u)
	if ascii {
		b := make([]byte, len(u))
		for i, c := range u {
			b[i] = byte(c)
		}
		return &jsString{s: unsafe.String(unsafe.SliceData(b), len(b)), n: len(u), nb: len(u), ascii: true}
	}
	st := &jsString{left: unitsLeaf, u: unsafe.SliceData(u), n: len(u), nb: nb}
	if c := cap(u); c-len(u) > len(u)/subShareRatio {
		st.bk = &strBacking{u: u[:c]} // charge the spare capacity too
	}
	return st
}

// wtf8LenOfUnits returns the length of the canonical WTF-8 form of u and
// whether u is all ASCII.
func wtf8LenOfUnits(u []uint16) (nb int, ascii bool) {
	ascii = true
	for i := 0; i < len(u); i++ {
		switch c := u[i]; {
		case c < 0x80:
			nb++
		case c < 0x800:
			nb += 2
			ascii = false
		case c >= 0xD800 && c <= 0xDBFF && i+1 < len(u) && u[i+1] >= 0xDC00 && u[i+1] <= 0xDFFF:
			nb += 4
			i++
			ascii = false
		default:
			nb += 3
			ascii = false
		}
	}
	return nb, ascii
}

// unitsOnly reports whether s is held as UTF-16 units only (not yet
// converted to WTF-8).
func (s *jsString) unitsOnly() bool { return s.left == unitsLeaf }

func unitString(c uint16) *jsString {
	if c < 0x80 {
		return strCache[c]
	}
	return newStringFromUnits([]uint16{c})
}

// Len returns the length in UTF-16 code units.
func (s *jsString) Len() int { return s.n }

func (s *jsString) isRope() bool { return s.left != nil && s.left != unitsLeaf }

// flat returns the canonical WTF-8 representation, flattening ropes and
// converting units-only strings.
func (s *jsString) flat() string {
	if s.left == nil {
		return s.s
	}
	if s.left == unitsLeaf {
		b := wtf8.AppendUTF16(make([]byte, 0, s.nb), unsafe.Slice(s.u, s.n))
		s.s = unsafe.String(unsafe.SliceData(b), len(b))
		s.nb = len(b)
		s.left = nil
		return s.s
	}
	buf := make([]byte, 0, s.nb)
	stack := make([]*jsString, 0, 16)
	stack = append(stack, s)
	ascii := s.ascii
	for len(stack) > 0 {
		x := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if x.left == unitsLeaf {
			x.flat() // (concatStrings converts its operands: not reached)
		}
		if x.left != nil {
			stack = append(stack, x.right, x.left)
			continue
		}
		if ascii {
			buf = append(buf, x.s...)
		} else {
			buf = wtf8.AppendString(buf, x.s)
		}
	}
	s.s = unsafe.String(unsafe.SliceData(buf), len(buf))
	s.nb = len(s.s)
	s.left, s.right = nil, nil
	return s.s
}

// prefixGo returns the first maxUnits code units of s as valid UTF-8,
// the same text as s.Substring(0, maxUnits).GoString() (lone surrogates,
// also a pair the bound splits, become U+FFFD), reading only the rope
// leaves and bytes it needs: unlike Substring it neither flattens a rope
// nor builds the UTF-16 view. Its work is bounded by maxUnits plus the
// number of rope nodes on the way to the first leaves (the depth of the
// rope the page built), not by the length of s.
func (s *jsString) prefixGo(maxUnits int) string {
	if maxUnits <= 0 {
		return ""
	}
	buf := make([]byte, 0, min(s.nb, 3*maxUnits))
	left := maxUnits
	stack := []*jsString{s}
	for len(stack) > 0 && left > 0 {
		x := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch {
		case x.left == unitsLeaf:
			u := unsafe.Slice(x.u, x.n)[:min(left, x.n)]
			left -= len(u)
			if len(u) > 0 && !(len(u) > 1 && isHighUnit(u[0]) && isLowUnit(u[1])) {
				// the first unit may complete a pair the previous leaf
				// ended with (as flat joins leaves)
				buf = wtf8.AppendUnit(buf, u[0])
				u = u[1:]
			}
			buf = wtf8.AppendUTF16(buf, u)
		case x.left != nil:
			stack = append(stack, x.right, x.left)
		case x.ascii:
			k := min(left, len(x.s))
			buf = append(buf, x.s[:k]...)
			left -= k
		default:
			// WTF-8: one unit per sequence of up to three bytes, two
			// for a four-byte one (a pair)
			i, split := 0, false
			for i < len(x.s) && left > 0 {
				w, units := 1, 1
				switch c := x.s[i]; {
				case c >= 0xF0:
					w, units = 4, 2
				case c >= 0xE0:
					w = 3
				case c >= 0xC0:
					w = 2
				}
				if i+w > len(x.s) {
					break
				}
				if units > left {
					split = true // the bound falls inside the pair
					break
				}
				i += w
				left -= units
			}
			buf = wtf8.AppendString(buf, x.s[:i])
			if split {
				r, _ := wtf8.DecodeRune(x.s[i:])
				buf = wtf8.AppendRune(buf, 0xD800+(r-0x10000)>>10) // its high half
				left = 0
			}
		}
	}
	return wtf8.ToValidUTF8(unsafe.String(unsafe.SliceData(buf), len(buf)))
}

func isHighUnit(c uint16) bool { return c >= 0xD800 && c <= 0xDBFF }
func isLowUnit(c uint16) bool  { return c >= 0xDC00 && c <= 0xDFFF }

// units returns the UTF-16 code units (cached for non-ASCII strings).
func (s *jsString) units() []uint16 {
	if s.u != nil {
		return unsafe.Slice(s.u, s.n)
	}
	f := s.flat()
	var u []uint16
	if s.ascii {
		u = make([]uint16, len(f))
		for i := 0; i < len(f); i++ {
			u[i] = uint16(f[i])
		}
	} else {
		u = wtf8.AppendToUTF16(make([]uint16, 0, s.n), f)
	}
	if len(u) > 0 {
		s.u = unsafe.SliceData(u)
	}
	return u
}

// At returns the UTF-16 code unit at index i (0 <= i < Len()).
func (s *jsString) At(i int) uint16 {
	if s.ascii && s.left == nil {
		return uint16(s.s[i])
	}
	return s.atSlow(i)
}

func (s *jsString) atSlow(i int) uint16 {
	if s.ascii {
		return uint16(s.flat()[i])
	}
	return s.units()[i]
}

// CodePointAt returns the code point at i and the number of units it spans.
func (s *jsString) CodePointAt(i int) (rune, int) {
	c := s.At(i)
	if c >= 0xD800 && c <= 0xDBFF && i+1 < s.n {
		d := s.At(i + 1)
		if d >= 0xDC00 && d <= 0xDFFF {
			return (rune(c)-0xD800)<<10 + (rune(d) - 0xDC00) + 0x10000, 2
		}
	}
	return rune(c), 1
}

// GoString returns a valid UTF-8 Go string (lone surrogates become U+FFFD).
func (s *jsString) GoString() string { return wtf8.ToValidUTF8(s.flat()) }

func (s *jsString) String() string { return s.GoString() }

// Equals compares two strings.
func (s *jsString) Equals(o *jsString) bool {
	if s == o {
		return true
	}
	if s.n != o.n || s.nb != o.nb && s.left == nil && o.left == nil {
		return false
	}
	return s.flat() == o.flat()
}

// Compare compares strings by UTF-16 code units: -1, 0, 1.
func (s *jsString) Compare(o *jsString) int {
	if s.ascii && o.ascii {
		return strings.Compare(s.flat(), o.flat())
	}
	if s.unitsOnly() || o.unitsOnly() {
		return compareUnitSeqs(s.units(), o.units())
	}
	a, b := s.flat(), o.flat()
	// Byte order of WTF-8 equals code point order; UTF-16 order differs only
	// for supplementary characters vs U+E000..U+FFFF. Fall back to units
	// when both contain non-BMP.
	if !hasSupplementary(a) && !hasSupplementary(b) {
		return strings.Compare(a, b)
	}
	return compareUnitSeqs(s.units(), o.units())
}

// compareUnitSeqs compares UTF-16 code unit sequences: -1, 0, 1.
func compareUnitSeqs(ua, ub []uint16) int {
	n := len(ua)
	if len(ub) < n {
		n = len(ub)
	}
	for i := 0; i < n; i++ {
		if ua[i] != ub[i] {
			if ua[i] < ub[i] {
				return -1
			}
			return 1
		}
	}
	switch {
	case len(ua) < len(ub):
		return -1
	case len(ua) > len(ub):
		return 1
	}
	return 0
}

func hasSupplementary(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0xF0 {
			return true
		}
	}
	return false
}

// Substring returns units [from, to).
func (s *jsString) Substring(from, to int) *jsString {
	if from <= 0 && to >= s.n {
		return s
	}
	if from >= to {
		return emptyString
	}
	if s.ascii {
		if to-from == 1 {
			return strCache[s.flat()[from]]
		}
		f := s.flat()
		size := to - from
		bb := s.byteBacking()
		if size < subShareMin || size*subShareRatio < len(bb) {
			return &jsString{s: strings.Clone(f[from:to]), n: size, nb: size, ascii: true}
		}
		r := &jsString{s: f[from:to], n: size, nb: size, ascii: true}
		var ub []uint16
		if ub = s.unitBacking(); ub != nil && size*subShareRatio >= len(ub) {
			// share the UTF-16 view too (a lexer that slices off one
			// token at a time and runs regexps on the rest would
			// otherwise convert the remaining text for every token)
			r.u = (*uint16)(unsafe.Add(unsafe.Pointer(s.u), 2*from))
		} else {
			ub = nil
		}
		if len(bb) > size || len(ub) > size {
			r.bk = s.sharedBacking(bb, ub)
		}
		return r
	}
	u := s.units()
	size := to - from
	ub := s.unitBacking()
	if size < subShareMin || size*subShareRatio < len(ub) {
		return newStringFromUnits(append([]uint16(nil), u[from:to]...))
	}
	// share the units (they are immutable); the WTF-8 form is built now
	r := newStringFromUnits(u[from:to:to])
	if r.u != nil && len(ub) > size {
		r.bk = &strBacking{u: ub}
	}
	return r
}

// concatStrings concatenates with rope support.
func concatStrings(a, b *jsString) *jsString {
	if a.n == 0 {
		return b
	}
	if b.n == 0 {
		return a
	}
	// units-only operands get their WTF-8 form (the paths below read the
	// bytes of flat operands and the children of ropes)
	if a.left == unitsLeaf {
		a.flat()
	}
	if b.left == unitsLeaf {
		b.flat()
	}
	// Repeated single-byte prepends would copy the growing suffix into
	// a fresh append buffer every time. Keep it for the short-head merge.
	prepend := a.nb == 1 && b.ascii && b.nb > 64 && (b.buf != nil || b.left != nil)
	// A rope's nb is only an upper bound: flattening joins a lone high and
	// a lone low surrogate at an inner seam into one 4-byte sequence. The
	// append-buffer paths below write len(b.flat()) bytes, so b (small
	// there) is flattened first to make its byte length exact.
	if b.left != nil && b.nb <= strBufStart && !prepend &&
		((a.left == nil && (a.ascii || b.ascii)) ||
			(a.left != nil && a.right.buf != nil && (a.right.ascii || b.ascii))) {
		b.flat()
	}
	nb := a.nb + b.nb
	n, ascii := a.n+b.n, a.ascii && b.ascii
	// (a.ascii || b.ascii: no surrogate halves join at the seam, so the
	// bytes simply concatenate)
	// Append buffers are for adding small pieces (s + s style doubling
	// stays a rope, so it costs no memory until flattened).
	if a.left == nil && (a.ascii || b.ascii) && b.nb <= strBufStart && !prepend {
		if a.buf != nil {
			if r := a.extend(b, n, nb, ascii); r != nil {
				return r
			}
		} else if nb > 48 && a.nb <= strBufStart {
			return newBufString(a.s, b.flat(), n, nb, ascii)
		}
	}
	if a.left != nil && a.right.buf != nil && (a.right.ascii || b.ascii) && b.nb <= strBufStart {
		r := a.right
		if t := r.extend(b, r.n+b.n, r.nb+b.nb, r.ascii && b.ascii); t != nil {
			return &jsString{left: a.left, right: t, n: n, nb: nb, ascii: ascii}
		}
	}
	if nb <= 48 {
		return newFlatStringKnown(wtf8.Concat(a.flat(), b.flat()), a.n+b.n, a.ascii && b.ascii)
	}
	// keep left-deep ropes from s += "x" loops compact by merging short tails
	if a.left != nil && a.right.left == nil && b.left == nil && a.right.nb+b.nb <= 64 {
		r := a.right
		var merged *jsString
		if r.ascii || b.ascii {
			merged = newBufString(r.s, b.s, r.n+b.n, r.nb+b.nb, r.ascii && b.ascii)
		} else {
			merged = newFlatStringKnown(wtf8.Concat(r.s, b.flat()), r.n+b.n, false)
		}
		return &jsString{left: a.left, right: merged, n: a.n + b.n, nb: nb, ascii: a.ascii && b.ascii}
	}
	// and right-deep ropes from s = "x" + s loops likewise
	if b.left != nil && b.left.left == nil && a.left == nil && a.nb+b.left.nb <= 64 {
		l := b.left
		merged := newFlatStringKnown(wtf8.Concat(a.s, l.s), a.n+l.n, a.ascii && l.ascii)
		return &jsString{left: merged, right: b.right, n: a.n + b.n, nb: nb, ascii: a.ascii && b.ascii}
	}
	return &jsString{left: a, right: b, n: a.n + b.n, nb: nb, ascii: a.ascii && b.ascii}
}

// extend returns a+b appended in place in a's buffer (or moved to a
// larger buffer when it is full), or nil if a no longer ends its buffer's
// claimed bytes. a is flat and buffered, and a or b is ASCII.
func (a *jsString) extend(b *jsString, n, _ int, ascii bool) *jsString {
	buf := a.buf
	if buf.used.Load() != int64(a.nb) {
		return nil
	}
	bs := b.flat()
	nb := a.nb + len(bs)
	if nb > cap(buf.b) {
		return newBufString(a.s, bs, n, nb, ascii)
	}
	if !buf.used.CompareAndSwap(int64(a.nb), int64(nb)) {
		return nil
	}
	copy(buf.b[a.nb:nb], bs)
	return &jsString{s: unsafe.String(unsafe.SliceData(buf.b), nb), buf: buf, n: n, nb: nb, ascii: ascii}
}

// newBufString returns the flat string as+bs (n units) at the
// start of a new append buffer.
func newBufString(as, bs string, n, _ int, ascii bool) *jsString {
	nb := len(as) + len(bs)
	c := 2 * nb
	if nb > 1<<24 {
		c = nb + nb/4
	}
	if c < 64 {
		c = 64
	}
	b := make([]byte, 0, c)
	b = append(b, as...)
	b = append(b, bs...)
	buf := &strBuf{b: b[:c]}
	buf.used.Store(int64(nb))
	return &jsString{s: unsafe.String(unsafe.SliceData(b), nb), buf: buf, n: n, nb: nb, ascii: ascii}
}

func newFlatStringKnown(s string, n int, ascii bool) *jsString {
	if ascii && len(s) == 1 {
		return strCache[s[0]]
	}
	return &jsString{s: s, n: n, nb: len(s), ascii: ascii}
}

// stringBuilder accumulates a JS string.
type stringBuilder struct {
	buf     []byte
	n       int
	ascii   bool
	charged int // bytes of buf already charged to a Runtime
}

func newStringBuilder() *stringBuilder { return &stringBuilder{ascii: true} }

func (b *stringBuilder) appendStr(s *jsString) {
	if s.unitsOnly() {
		b.appendUnits(unsafe.Slice(s.u, s.n))
		return
	}
	f := s.flat()
	if s.ascii {
		b.buf = append(b.buf, f...)
	} else {
		b.ascii = false
		b.buf = wtf8.AppendString(b.buf, f)
	}
	b.n += s.n
}

// appendSub appends units [from, to) of s.
func (b *stringBuilder) appendSub(s *jsString, from, to int) {
	if from >= to {
		return
	}
	if s.ascii {
		b.buf = append(b.buf, s.flat()[from:to]...)
		b.n += to - from
		return
	}
	b.appendUnits(s.units()[from:to])
}

func (b *stringBuilder) appendASCII(s string) {
	b.buf = append(b.buf, s...)
	b.n += len(s)
}

// appendWTF8 appends canonical WTF-8.
func (b *stringBuilder) appendWTF8(s string) {
	if wtf8.IsASCII(s) {
		b.appendASCII(s)
		return
	}
	b.ascii = false
	b.buf = wtf8.AppendString(b.buf, s)
	b.n += wtf8.Len16(s)
}

func (b *stringBuilder) appendUnit(c uint16) {
	if c >= 0x80 {
		b.ascii = false
	}
	b.buf = wtf8.AppendUnit(b.buf, c)
	b.n++
}

func (b *stringBuilder) appendRune(r rune) {
	if r >= 0x10000 {
		b.ascii = false
		b.buf = wtf8.AppendRune(b.buf, r)
		b.n += 2
		return
	}
	b.appendUnit(uint16(r))
}

func (b *stringBuilder) appendUnits(u []uint16) {
	if len(u) == 0 {
		return
	}
	i := 0
	if c := u[0]; c >= 0xDC00 && c <= 0xDFFF {
		b.buf = wtf8.AppendUnit(b.buf, c) // (joins a lone high surrogate at the seam)
		i = 1
	}
	ascii := true
	for _, c := range u[i:] {
		if c >= 0x80 {
			ascii = false
			break
		}
	}
	if !ascii || i > 0 {
		b.ascii = false
	}
	b.buf = wtf8.AppendUTF16(b.buf, u[i:])
	b.n += len(u)
}

func (b *stringBuilder) len() int { return b.n }

func (b *stringBuilder) String() *jsString {
	return newFlatStringKnown(string(b.buf), b.n, b.ascii)
}

type sbMark struct {
	nb, n int
	ascii bool
}

func (b *stringBuilder) mark() sbMark { return sbMark{len(b.buf), b.n, b.ascii} }

func (b *stringBuilder) reset(m sbMark) {
	b.buf = b.buf[:m.nb]
	b.n = m.n
	b.ascii = m.ascii
}
