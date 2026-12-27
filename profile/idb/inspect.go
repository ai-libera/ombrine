package idb

import (
	"bytes"
	"sort"
	"strings"
	"unicode/utf8"

	"browser/profile/idb/kv"
)

// Inspection describes one already loaded, committed database. Partial
// indicates that a store, record or value exceeded the inspection limits.
type Inspection struct {
	Available, Busy, Partial, StoreFound bool
	Version                              uint64
	Stores                               []string
	Records                              []InspectRecord
}

// InspectRecord contains a bounded copy of the encoded value. Omitted
// indicates that the key was retained but the value was too large.
type InspectRecord struct {
	Key     Key
	Value   []byte
	Size    int
	Omitted bool
}

// InspectDatabase lists a database's stores and, when store is non-nil,
// reads up to 50 records of that exact object store. The empty string is
// a valid database or store name. Never use a display label as a name.
//
// InspectDatabases or a site operation must already have loaded the
// factory. Do not scan here: cold initialization can recover database
// files. No connection, transaction, effect or access notification is made.
func (f *Factory) InspectDatabase(database string, store *string) (out Inspection) {
	const (
		maxName    = 512
		maxStores  = 64
		maxProbes  = 256
		nameBudget = 16 << 10
	)
	valid := func(name string) bool { return len(name) <= maxName && utf8.ValidString(name) }
	if f == nil || !valid(database) || store != nil && !valid(*store) {
		return out
	}
	if !f.mu.TryLock() {
		return Inspection{Busy: true}
	}
	defer f.mu.Unlock()
	if f.closed || !f.scanned || f.broken[fileName(database)] {
		return out
	}
	db := f.dbs[database]
	if db == nil {
		return out
	}
	// The schema itself may be provisional during a version change.
	// Also reject queued upgrades/deletions and waiting transactions.
	if len(db.txs) != 0 || len(db.queue) != 0 {
		return Inspection{Busy: true}
	}
	if db.store == nil || db.version() == 0 || db.name != database || db.schema.Name != database {
		return out
	}
	out.Available, out.Version = true, db.schema.Version
	// Verify uniqueness before resolving a name to a numeric prefix. Fail
	// closed if the full check would exceed the metadata probe budget.
	if len(db.schema.Stores) > maxProbes {
		out.Partial = true
		return out
	}
	ids, names := make(map[int64]bool), make(map[string]bool)
	var selected int64
	budget := nameBudget
	for _, s := range db.schema.Stores {
		if s == nil || s.ID <= 0 || s.ID >= db.schema.NextStoreID || ids[s.ID] {
			return Inspection{}
		}
		ids[s.ID] = true
		if !valid(s.Name) {
			out.Partial = true
			continue
		}
		if names[s.Name] {
			return Inspection{}
		}
		names[s.Name] = true
		if len(out.Stores) == maxStores || len(s.Name) > budget {
			out.Partial = true
			continue
		}
		budget -= len(s.Name)
		out.Stores = append(out.Stores, strings.Clone(s.Name))
		if store != nil && *store == s.Name {
			selected = s.ID
		}
	}
	sort.Strings(out.Stores)
	if selected == 0 {
		return out
	}
	rows, partial, err := db.store.InspectPrefix(dataPrefix(selected))
	if err != nil {
		return Inspection{Busy: err == kv.ErrTxnOpen}
	}
	out.StoreFound, out.Partial = true, out.Partial || partial
	for _, row := range rows {
		key, ok := decodeDataKey(row.Key)
		if !ok || !bytes.Equal(dataKey(selected, key), row.Key) {
			return Inspection{}
		}
		out.Records = append(out.Records, InspectRecord{
			Key: key, Value: row.Value, Size: row.Size, Omitted: row.Value == nil,
		})
	}
	return out
}
