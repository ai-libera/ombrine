package kv

import (
	"bytes"
	"math"
)

// InspectEntry is a copy from a committed prefix. A nil Value means that
// the size was recorded but the value was too large to copy.
type InspectEntry struct {
	Key, Value []byte
	Size       int
}

// InspectPrefix reads a small sample for the browser's storage inspector.
// Unlike Ascend followed by Get, it checks key and value sizes in the tree
// before copying anything or reading from the log. It never opens a
// transaction. Uncommitted writes are visible in the tree, so reject even
// a single outstanding transaction while holding the same lock as Begin.
func (s *Store) InspectPrefix(prefix []byte) (rows []InspectEntry, partial bool, err error) {
	const (
		maxRows  = 50
		maxKey   = 1 << 10
		maxValue = 32 << 10
		maxBytes = 112 << 10 // reserve 16 KiB for the store name list
	)
	if len(prefix) == 0 || len(prefix) > maxKey {
		return nil, false, ErrKeyTooLarge
	}
	if !s.mu.TryLock() {
		return nil, false, ErrTxnOpen
	}
	defer s.mu.Unlock()
	if s.closed {
		return nil, false, ErrClosed
	}
	if s.broken != nil {
		return nil, false, s.broken
	}
	if s.openTxns != 0 {
		return nil, false, ErrTxnOpen
	}
	probes, budget := 0, maxBytes
	s.t.ascend(prefix, true, func(e *entry) bool {
		if !bytes.HasPrefix(e.key, prefix) {
			return false
		}
		if probes == maxRows {
			partial = true
			return false
		}
		probes++
		if len(e.key)-len(prefix) > maxKey || len(e.key) > budget {
			partial = true
			return true
		}
		if uint64(e.n) > uint64(math.MaxInt) || e.inline && uint64(len(e.val)) != uint64(e.n) {
			err = ErrValueTooLarge
			return false
		}
		row := InspectEntry{Key: cloneBytes(e.key), Size: int(e.n)}
		budget -= len(e.key)
		if row.Size > maxValue || row.Size > budget {
			partial = true
		} else {
			row.Value, err = s.readValue(e)
			if err != nil {
				return false
			}
			budget -= row.Size
		}
		rows = append(rows, row)
		return true
	})
	if err != nil {
		return nil, false, err
	}
	return rows, partial, nil
}
