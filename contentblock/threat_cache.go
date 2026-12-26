package contentblock

import (
	"encoding/binary"
	"hash/crc32"
)

// Binary form of a compiled ThreatIndex (threats.bin in the profile):
//
//	"CBLKTHR" threatFormatVersion(u8) metaLen(u32) meta
//	lists: count(u32) + [id(str) cat(u8) hosts(u32) urls(u32) broad(u32)
//	       ignored(u32) expiresHours(u32) truncated(u8) title(str)]
//	hosts: keys(u64s) vals(u16s)
//	urls:  keys(u64s) vals(u16s)
//	crc32(IEEE) of everything before (u32)
//
// The hashSet directory is rebuilt in linear time on decode, so a
// corrupt or hostile file cannot forge directory offsets. Every count,
// flag bit, list index and sort order is validated before returning.

const (
	threatMagic         = "CBLKTHR"
	threatFormatVersion = 1
	threatCacheFile     = "threats.bin"
	maxThreatCacheBytes = 64 << 20
)

// Encode returns the binary form of ix with an opaque meta string (the
// Service stores the fingerprint of the threat lists it was built from)
// and optional per-list build stats.
func (ix *ThreatIndex) Encode(meta string, stats map[string]ThreatListStats) []byte {
	if ix == nil {
		ix = &ThreatIndex{}
	}
	capHint := len(ix.hosts.keys)*10 + len(ix.urls.keys)*10 + 1024
	w := &encoder{b: make([]byte, 0, capHint)}
	w.b = append(w.b, threatMagic...)
	w.b = append(w.b, threatFormatVersion)
	w.str(meta)
	w.u32(uint32(len(ix.lists)))
	for _, lr := range ix.lists {
		w.str(lr.id)
		w.b = append(w.b, byte(lr.cat))
		st := stats[lr.id]
		w.u32(uint32(max(0, st.Hosts)))
		w.u32(uint32(max(0, st.URLs)))
		w.u32(uint32(max(0, st.Broad)))
		w.u32(uint32(max(0, st.Ignored)))
		w.u32(uint32(max(0, st.ExpiresHours)))
		if st.Truncated {
			w.b = append(w.b, 1)
		} else {
			w.b = append(w.b, 0)
		}
		w.str(truncate(st.Title, 128))
	}
	w.u64s(ix.hosts.keys)
	w.u16s(ix.hosts.vals)
	w.u64s(ix.urls.keys)
	w.u16s(ix.urls.vals)
	w.u32(crc32.ChecksumIEEE(w.b))
	return w.b
}

// DecodeThreatMeta returns the meta string of an encoded ThreatIndex
// without decoding the tables.
func DecodeThreatMeta(data []byte) (string, error) {
	if len(data) > maxThreatCacheBytes || len(data) < len(threatMagic)+1+8 {
		return "", ErrBadCache
	}
	if string(data[:len(threatMagic)]) != threatMagic || data[len(threatMagic)] != threatFormatVersion {
		return "", ErrBadCache
	}
	r := &decoder{b: data[len(threatMagic)+1 : len(data)-4]}
	m := r.str()
	if r.err {
		return "", ErrBadCache
	}
	return m, nil
}

// DecodeThreatIndex parses and validates the binary form produced by
// (*ThreatIndex).Encode.
func DecodeThreatIndex(data []byte) (*ThreatIndex, string, map[string]ThreatListStats, error) {
	if len(data) > maxThreatCacheBytes || len(data) < len(threatMagic)+1+8 {
		return nil, "", nil, ErrBadCache
	}
	body, sum := data[:len(data)-4], binary.LittleEndian.Uint32(data[len(data)-4:])
	if crc32.ChecksumIEEE(body) != sum {
		return nil, "", nil, ErrBadCache
	}
	if string(body[:len(threatMagic)]) != threatMagic || body[len(threatMagic)] != threatFormatVersion {
		return nil, "", nil, ErrBadCache
	}
	r := &decoder{b: body[len(threatMagic)+1:]}
	meta := r.str()
	nl := r.count(4)
	if r.err || nl > maxThreatLists {
		return nil, "", nil, ErrBadCache
	}
	lists := make([]threatListRef, nl)
	var stats map[string]ThreatListStats
	if nl > 0 {
		stats = make(map[string]ThreatListStats, nl)
	}
	for i := range lists {
		id := r.str()
		catb := r.take(1)
		hosts := r.u32()
		urls := r.u32()
		broad := r.u32()
		ignored := r.u32()
		exp := r.u32()
		truncb := r.take(1)
		title := r.str()
		if r.err || len(id) > 128 || len(title) > 256 || catb == nil || truncb == nil {
			return nil, "", nil, ErrBadCache
		}
		cat := ThreatCategory(catb[0])
		if cat > ThreatMalware || truncb[0] > 1 {
			return nil, "", nil, ErrBadCache
		}
		lists[i] = threatListRef{id: id, cat: cat}
		stats[id] = ThreatListStats{
			Hosts:        int(hosts),
			URLs:         int(urls),
			Broad:        int(broad),
			Ignored:      int(ignored),
			ExpiresHours: int(exp),
			Truncated:    truncb[0] == 1,
			Title:        title,
		}
	}
	hKeys := r.u64s()
	hVals := r.u16s()
	uKeys := r.u64s()
	uVals := r.u16s()
	if r.err || len(r.b) != 0 {
		return nil, "", nil, ErrBadCache
	}
	if !validThreatTable(hKeys, hVals, nl, true) || !validThreatTable(uKeys, uVals, nl, false) {
		return nil, "", nil, ErrBadCache
	}
	ix := &ThreatIndex{
		hosts: buildHashSetDir(hKeys, hVals),
		urls:  buildHashSetDir(uKeys, uVals),
		lists: lists,
	}
	return ix, meta, stats, nil
}

const validThreatValMask = tvListMask | tvDocOnly | tvHost | tvHasURLs

func validThreatTable(keys []uint64, vals []uint16, nLists int, isHost bool) bool {
	if len(keys) != len(vals) || len(keys) > MaxThreatEntries {
		return false
	}
	for i, k := range keys {
		if i > 0 && k <= keys[i-1] {
			return false // must be strictly increasing (binary search)
		}
		v := vals[i]
		if v&^validThreatValMask != 0 {
			return false
		}
		if isHost {
			if v&tvHost != 0 {
				if int(v&tvListMask) >= nLists {
					return false
				}
			} else if v&tvHasURLs == 0 {
				return false
			}
		} else {
			if v&(tvHost|tvHasURLs) != 0 || int(v&tvListMask) >= nLists {
				return false
			}
		}
	}
	return true
}
