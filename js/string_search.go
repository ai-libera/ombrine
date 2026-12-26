package js

import (
	"slices"
	"strings"
	"unsafe"

	"browser/js/internal/wtf8"
)

const searchChunk = 1 << 16

// Fill the destination directly from rope leaves. Recurse only into the
// smaller child so even a skewed rope needs at most log2(n) stack frames.
func (rt *Runtime) fillSearch(s *jsString, bytes []byte, units []uint16, off int) error {
	for s.isRope() && (bytes != nil || s.u == nil) {
		if err := rt.checkInterrupt(); err != nil {
			return err
		}
		l, r := s.left, s.right
		if l.n < r.n {
			if err := rt.fillSearch(l, bytes, units, off); err != nil {
				return err
			}
			off += l.n
			s = r
		} else {
			if err := rt.fillSearch(r, bytes, units, off+l.n); err != nil {
				return err
			}
			s = l
		}
	}
	if bytes == nil && s.u != nil {
		u := s.units()
		for len(u) > 0 {
			if err := rt.checkInterrupt(); err != nil {
				return err
			}
			n := min(len(u), searchChunk)
			copy(units[off:], u[:n])
			off += n
			u = u[n:]
		}
		return nil
	}
	f := s.s
	for len(f) > 0 {
		if err := rt.checkInterrupt(); err != nil {
			return err
		}
		n := min(len(f), searchChunk)
		if bytes != nil {
			copy(bytes[off:], f[:n])
			off += n
		} else {
			// Keep each WTF-8 sequence in one chunk.
			for n < len(f) && f[n]&0xc0 == 0x80 {
				n--
			}
			off = len(wtf8.AppendToUTF16(units[:off], f[:n]))
		}
		f = f[n:]
	}
	return nil
}

// These views stay cached on the string, so their charges live until
// the normal reachable-heap recount.
func (rt *Runtime) searchUnits(s *jsString) ([]uint16, error) {
	if s.u != nil || s.n == 0 {
		return s.units(), nil
	}
	if err := rt.checkInterrupt(); err != nil {
		return nil, err
	}
	if err := rt.chargeMem(2 * s.n); err != nil {
		return nil, err
	}
	u := make([]uint16, s.n)
	if err := rt.fillSearch(s, nil, u, 0); err != nil {
		return nil, err
	}
	s.u = unsafe.SliceData(u)
	return u, nil
}

func (rt *Runtime) searchASCII(s *jsString) (string, error) {
	if s.left == nil {
		return s.s, nil
	}
	if err := rt.checkInterrupt(); err != nil {
		return "", err
	}
	if err := rt.chargeMem(s.n); err != nil {
		return "", err
	}
	b := make([]byte, s.n)
	if err := rt.fillSearch(s, b, nil, 0); err != nil {
		return "", err
	}
	s.s = unsafe.String(unsafe.SliceData(b), len(b))
	s.left, s.right = nil, nil
	return s.s, nil
}

// A split or replaceAll reuses one table for all non-overlapping matches.
type stringSearch struct {
	lps      []int32
	anchored bool
}

func (q *stringSearch) release(rt *Runtime) {
	rt.mem.inflight -= int64(len(q.lps)) * 4
	q.lps = nil
}

func (q *stringSearch) reserve(rt *Runtime, n int) error {
	// Scratch has no heap root. Check the prospective allocation as extra
	// and keep it in flight across any recount until the last scan ends.
	size := int64(n) * 4
	used := max(rt.MemoryUsage(), rt.mem.live+rt.mem.inflight)
	if limit := rt.memLimit; limit > 0 && (size > limit || (used+size > limit && !rt.memCheck(size))) {
		rt.interruptCurrent(oomReason)
		return &InterruptedError{Reason: oomReason}
	}
	if err := rt.checkInterrupt(); err != nil {
		return err
	}
	rt.mem.inflight += size
	q.lps = make([]int32, n)
	return nil
}

// Search candidate starts in [lo, hi], in either direction.
func (q *stringSearch) find(rt *Runtime, s, sub *jsString, lo, hi int, reverse bool) (int, error) {
	hi = min(hi, s.n-sub.n)
	if lo > hi {
		return -1, nil
	}
	if sub.n == 0 {
		if reverse {
			return hi, nil
		}
		return lo, nil
	}
	if s.ascii {
		if !sub.ascii {
			return -1, nil
		}
		a, err := rt.searchASCII(s)
		if err != nil {
			return -1, err
		}
		b, err := rt.searchASCII(sub)
		if err != nil {
			return -1, err
		}
		if hi-lo+sub.n <= searchChunk || sub.n <= 32 {
			// Partition candidate starts, retaining the overlap at each seam.
			for lo <= hi {
				start, end := lo, hi
				if reverse {
					start = max(lo, hi-searchChunk+1)
				} else {
					end = min(hi, lo+searchChunk-1)
				}
				window := a[start : end+len(b)]
				var i int
				if reverse {
					i = strings.LastIndex(window, b)
					hi = start - 1
				} else {
					i = strings.Index(window, b)
					lo = end + 1
				}
				if i >= 0 {
					return start + i, nil
				}
				if lo <= hi {
					if err := rt.checkInterrupt(); err != nil {
						return -1, err
					}
				}
			}
			return -1, nil
		}
		// The scan only reads these views.
		haystack := unsafe.Slice(unsafe.StringData(a), len(a))
		needle := unsafe.Slice(unsafe.StringData(b), len(b))
		return searchSequence(rt, q, haystack, needle, lo, hi, reverse)
	}
	a, err := rt.searchUnits(s)
	if err != nil {
		return -1, err
	}
	b, err := rt.searchUnits(sub)
	if err != nil {
		return -1, err
	}
	return searchSequence(rt, q, a, b, lo, hi, reverse)
}

func searchSequence[T byte | uint16](rt *Runtime, q *stringSearch, a, b []T, lo, hi int, reverse bool) (int, error) {
	n := len(b)
	first, step, start := 0, 1, lo
	if reverse {
		first, step, start = n-1, -1, hi
	}
	if q.anchored {
		for i := range b {
			if a[lo+i] != b[i] {
				return -1, nil
			}
			if i&0xfff == 0xfff {
				if err := rt.checkInterrupt(); err != nil {
					return -1, err
				}
			}
		}
		return lo, nil
	}
	if n <= 32 {
		key := b[0]
		for lo <= hi {
			end := min(hi, lo+4095)
			if reverse {
				end = max(lo, hi-4095)
				for i := hi; i >= end; i-- {
					if a[i] == key && slices.Equal(a[i:i+n], b) {
						return i, nil
					}
				}
				hi = end - 1
			} else {
				for k, c := range a[lo : end+1] {
					if c == key && slices.Equal(a[lo+k:lo+k+n], b) {
						return lo + k, nil
					}
				}
				lo = end + 1
			}
			if err := rt.checkInterrupt(); err != nil {
				return -1, err
			}
		}
		return -1, nil
	}
	// Count failure transitions too: one mismatch can unwind the
	// entire prefix. The same offsets work from either end.
	if q.lps == nil {
		if err := q.reserve(rt, n); err != nil {
			return -1, err
		}
		for i, j, work := 1, 0, 0; i < n; work++ {
			if work&0xfff == 0 {
				if err := rt.checkInterrupt(); err != nil {
					return -1, err
				}
			}
			if b[first+i*step] == b[first+j*step] {
				j++
				q.lps[i] = int32(j)
				i++
			} else if j > 0 {
				j = int(q.lps[j-1])
			} else {
				i++
			}
		}
	}
	for i, j, work := start+first, 0, 0; i >= lo && i < hi+n; work++ {
		if work&0xfff == 0 {
			if err := rt.checkInterrupt(); err != nil {
				return -1, err
			}
		}
		if a[i] == b[first+j*step] {
			j++
			if j == n {
				if reverse {
					return i, nil
				}
				return i - n + 1, nil
			}
			i += step
		} else if j > 0 {
			j = int(q.lps[j-1])
		} else {
			i += step
		}
	}
	return -1, nil
}

func (rt *Runtime) searchString(s, sub *jsString, lo, hi int, reverse bool) (int, error) {
	if !reverse && s.ascii && sub.ascii && s.left == nil && sub.left == nil && s.n-lo <= searchChunk && lo <= s.n && hi == s.n {
		i := strings.Index(s.s[lo:], sub.s)
		if i < 0 {
			return -1, nil
		}
		return i + lo, nil
	}
	var q stringSearch
	defer q.release(rt)
	return q.find(rt, s, sub, lo, hi, reverse)
}

func (rt *Runtime) matchesAt(s, sub *jsString, pos int) (Value, error) {
	q := stringSearch{anchored: true}
	i, err := q.find(rt, s, sub, pos, pos, false)
	return Bool(i >= 0), err
}

func (rt *Runtime) prepareSearchInput(s *jsString) error {
	if s.ascii {
		_, err := rt.searchASCII(s)
		return err
	}
	_, err := rt.searchUnits(s)
	return err
}
