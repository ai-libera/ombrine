package profile

import "browser/profile/idb"

// InspectIDB reads one already listed database of this exact partition.
// It never creates or reattaches a bucket or backend, touches its eviction
// timestamp, opens files or makes a connection. Call off the page loop.
func (p *Profile) InspectIDB(key StorageKey, database string, store *string) idb.Inspection {
	if p == nil || p.sm == nil || !key.Valid() {
		return idb.Inspection{}
	}
	m := p.sm
	m.mu.Lock()
	b := m.buckets[key]
	if m.closed || b == nil || b.key != key || b.detached || b.pruned || b.f == nil {
		m.mu.Unlock()
		return idb.Inspection{}
	}
	f := b.f
	m.mu.Unlock()
	// Serialize with wipes. Never hold the manager lock while acquiring a
	// backend lock: quota callbacks acquire these in the opposite order.
	if !b.ioMu.TryLock() {
		return idb.Inspection{Busy: true}
	}
	defer b.ioMu.Unlock()
	out := f.InspectDatabase(database, store)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.buckets[key] != b || b.pruned || b.f != f {
		return idb.Inspection{}
	}
	return out
}
