package engine

import (
	"browser/internal/i18n"
	"browser/profile/idb"
	"browser/webapi"
)

// The scope is captured on the target loop, from the document's own
// storage key. The only other inputs are exact names from the last
// committed listing. Neither a backend handle nor raw bytes enter the UI.
func (q *inspectAppStorage) readDB(r *inspectDBRequest) *inspectDBResult {
	v := &inspectDBResult{request: r, Database: r.db.Label()}
	var snap idb.Inspection
	switch {
	case q.profile != nil:
		snap = q.profile.InspectIDB(q.key, r.db.Name, r.store)
	case q.memory != nil:
		snap = q.memory.IndexedDB().InspectDatabase(r.db.Name, r.store)
	}
	switch {
	case snap.Busy:
		v.Note = i18n.T("inspectdb.busy", "Database busy. Refresh after the transaction finishes.")
		return v
	case !snap.Available || snap.Version != r.db.Version || r.store != nil && !snap.StoreFound:
		v.Note = inspectDBUnavailable()
		return v
	}
	v.Partial = snap.Partial
	for _, name := range snap.Stores {
		n := inspectDBLabel(name, 0)
		v.Partial = v.Partial || !n.Readable
		v.Stores = append(v.Stores, n)
	}
	if r.store == nil {
		return v
	}
	v.Selected = true
	v.Store = inspectDBLabel(*r.store, 0).Label()
	for _, rec := range snap.Records {
		key, keyOK := webapi.InspectIDBKey(rec.Key)
		if !keyOK {
			key = i18n.T("inspectdb.key", "Key unavailable")
			v.Partial = true
		}
		var value string
		var ok bool
		if !rec.Omitted {
			value, ok = webapi.InspectIDBValue(rec.Value)
		}
		if !ok {
			value = i18n.T("inspectdb.omitted", "No preview · {size}", "size", inspectSize(int64(rec.Size)))
			v.Partial = true
		}
		v.Rows = append(v.Rows, inspectKV{inspectText(key, 1024), inspectText(value, 1024)})
	}
	return v
}
