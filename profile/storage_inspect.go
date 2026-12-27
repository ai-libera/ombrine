package profile

import "strings"

// InspectReplace changes one already present Web Storage item if its
// value is still the exact snapshot the developer saw. It never creates
// a key or evicts data from other origins. A stale selection returns
// false without an error. Broadcast only after releasing storage locks.
func (s *Storage) InspectReplace(key, expected, value string) (bool, error) {
	if value == expected || s.noSave {
		return false, nil
	}
	if len(key) > MaxStorageBytes || len(value) > MaxStorageBytes {
		return false, ErrQuotaExceeded
	}
	key, value = strings.Clone(key), strings.Clone(value)
	if ok, err := s.replaceExisting(key, expected, value); !ok {
		return false, err
	}
	s.changed()
	// The editor is outside all subscribing windows. Send only the
	// origin, never an inspector URL or a document's path and query.
	(&StorageSub{s: s}).Publish(StorageChange{Key: key, OldValue: expected, NewValue: value, URL: s.origin + "/"})
	return true, nil
}

func (s *Storage) replaceExisting(key, expected, value string) (bool, error) {
	ss := s.set
	if ss != nil && len(value) > len(expected) {
		ss.growMu.Lock()
		defer ss.growMu.Unlock()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.m[key]
	if !ok || old != expected {
		return false, nil
	}
	ns, nu, nj := s.sizesAfterLocked(key, value, old, true)
	if ns > MaxStorageBytes || nu > StorageQuotaUnits || nj > maxStorageJSONBytes {
		return false, ErrQuotaExceeded
	}
	if delta := ns - s.size; delta > 0 && ss != nil {
		// The same cap and lock order as swapGrow. Do not call reserve,
		// which may evict other origins to make room for this write.
		ss.mu.Lock()
		ss.scanLocked()
		fits := ss.total+int64(delta) <= ss.limit
		ss.mu.Unlock()
		if !fits {
			return false, ErrQuotaExceeded
		}
	}
	s.applyLocked(key, value, true, ns, nu, nj)
	return true, nil
}
