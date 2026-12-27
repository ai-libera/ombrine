package engine

import (
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"browser/internal/i18n"
)

// Eligibility is decided before display sanitization. The snapshot keeps
// the displayed strings only, with one bit of editability per row.
const (
	inspectStorageKeyBytes   = 256
	inspectStorageValueBytes = 1024
)

func inspectStoragePlain(s string, max int) bool {
	if len(s) > max {
		return false
	}
	for _, r := range s {
		if !unicode.IsPrint(r) || r == unicode.ReplacementChar {
			return false
		}
	}
	return true
}

func (a *inspectStorageArea) noteEditable(key, value string, row inspectKV) {
	ok := key != "" && key == row.K && value == row.V && inspectStoragePlain(key, inspectStorageKeyBytes) &&
		strings.TrimSpace(key) == key && inspectStoragePlain(value, inspectStorageValueBytes)
	a.editable = append(a.editable, ok)
}

func (a *inspectStorageArea) editableSignature(h *fnvHash) { h.bool(a.editable...) }

type inspectStorageEntry struct {
	session bool
	row     inspectKV
}

type inspectStorageEditor struct {
	next, revision, open uint64
	visits               uint64
	rows                 map[uint64]inspectStorageEntry
	pending              *atomic.Bool
	undo                 inspectStorageEntry
	before               string
}

type inspectStorageEditView struct {
	ID, Revision              uint64
	Open, Undo, Busy, Session bool
}

func (s *inspectStorageEditor) signature(h *fnvHash) { h.int(int64(s.revision)) }

func (s *inspectStorageEditor) reset() {
	if s.pending != nil {
		s.pending.Store(true)
	}
	*s = inspectStorageEditor{}
}

func (s *inspectStorageEditor) leave() {
	if s.rows == nil && s.pending == nil {
		return
	}
	rev := s.revision
	s.reset()
	s.revision = rev + 1
}

// Only rows displayed in Storage have handles. Rebuild them from the
// current bounded snapshot, reusing an id only for an identical area,
// key and value. Unrelated insertions may have shifted its table index.
// In particular, two different keys can produce the same sanitized text.
func (s *inspectStorageEditor) panel(snap inspectSnap) []inspectStorageArea {
	if !snap.Answered || snap.View != "storage" || snap.Internal || !snap.currentDocument() {
		s.leave()
		return snap.Storage
	}
	if s.visits != snap.inspectEpoch {
		s.leave()
		s.visits = snap.inspectEpoch
	}
	prev := make(map[inspectStorageEntry]uint64, len(s.rows))
	for id, entry := range s.rows {
		prev[entry] = id
	}
	s.rows = make(map[uint64]inspectStorageEntry)
	var undo *inspectStorageEditView
	areas := append([]inspectStorageArea(nil), snap.Storage...)
	for i := range areas {
		a := &areas[i]
		if !a.Available || len(a.editable) != len(a.Rows) || a.Name != "localStorage" && a.Name != "sessionStorage" {
			continue
		}
		counts := make(map[string]int, len(a.Rows))
		for _, row := range a.Rows {
			counts[row.K]++
		}
		a.Edits = make([]*inspectStorageEditView, len(a.Rows))
		for j, row := range a.Rows {
			if !a.editable[j] || counts[row.K] != 1 {
				continue
			}
			entry := inspectStorageEntry{session: a.Name == "sessionStorage", row: row}
			id := prev[entry]
			if id == 0 {
				s.next++
				id = s.next
			}
			s.rows[id] = entry
			a.Edits[j] = &inspectStorageEditView{ID: id, Revision: s.revision, Session: entry.session,
				Open: s.open == id, Busy: s.pending != nil}
			if s.undo == entry {
				undo = a.Edits[j]
			}
		}
	}
	if _, ok := s.rows[s.open]; !ok {
		s.open = 0
	}
	if undo != nil {
		undo.Undo = s.open == 0
	} else if prev[s.undo] != 0 {
		// Once the saved entry disappears or changes, a later identical
		// value must not resurrect its Undo action.
		s.undo, s.before = inspectStorageEntry{}, ""
	}
	return areas
}

func (p *Page) inspectEditStorage(st *inspectDoc, tgt InspectTarget, q, view url.Values) string {
	value, single := q.Get("storageValue"), len(q["storageValue"]) == 1
	q.Del("storageValue")
	s := &st.storageEdit
	if s.pending != nil || st.snap.View != "storage" || !st.snap.currentDocument() ||
		inspectViewName(view) != "storage" || inspectViewName(q) != "storage" ||
		q.Get("document") != strconv.FormatUint(st.document, 10) || q.Get("revision") != strconv.FormatUint(s.revision, 10) ||
		s.visits != st.snap.inspectEpoch || st.snap.page.inspectEpoch.Load() != s.visits {
		return ""
	}
	id, err := strconv.ParseUint(q.Get("entry"), 10, 64)
	target, ok := s.rows[id]
	if err != nil || !ok {
		return ""
	}
	cmd := q.Get("cmd")
	switch cmd {
	case "edit":
		s.open = id
		s.revision++
		return ""
	case "cancel":
		if s.open == id {
			s.open = 0
			s.revision++
		}
		return ""
	case "save":
		if id != s.open || !single {
			return ""
		}
		if !inspectStoragePlain(value, inspectStorageValueBytes) || strings.TrimSpace(value) == "" {
			return i18n.T("inspectstore.invalid", "Enter a nonempty line of plain text up to 1024 bytes.")
		}
		if value == target.row.V {
			s.open = 0
			s.revision++
			return ""
		}
	case "undo":
		if s.open != 0 || target != s.undo {
			return ""
		}
		value = s.before
	default:
		return ""
	}

	// The ticket retires an unclaimed action on navigation, leaving the
	// panel or crossing a debugger pause. The profile checks the expected
	// value under its storage lock, including edits made by other tabs.
	ds, tp, gen, doc := p.cur, st.snap.page, st.snap.gen, st.document
	ticket := new(atomic.Bool)
	visits, until := s.visits, time.Now().Add(inspectSnapTimeout)
	s.pending = ticket
	s.revision++
	if !tp.post("internal-page", func() {
		var saved bool
		var failure error
		defer ds.post("internal-page", func() {
			if !ds.channelOK() || ds.ipage.insp != st || st.document != doc || s.pending != ticket {
				return
			}
			s.pending = nil
			s.revision++
			if failure != nil {
				ds.inspectToast(i18n.T("inspectstore.failed", "Could not save this value. Check the site’s storage limit."))
			} else {
				s.open = 0
				switch {
				case saved && cmd == "save":
					s.undo, s.before = target, target.row.V
					s.undo.row.V = value
				case cmd == "undo":
					s.undo, s.before = inspectStorageEntry{}, ""
				}
				if !saved {
					ds.inspectToast(i18n.T("inspectstore.stale", "The entry changed or is no longer available."))
				}
			}
			ds.inspectSnapshot(true)
		})
		if tp.cur == nil || tp.cur.gen != gen || tp.inspectEpoch.Load() != visits || tgt.Page() != tp ||
			p.running.Load() != ds || p.closing.Load() || tp.closing.Load() || time.Now().After(until) ||
			!ticket.CompareAndSwap(false, true) {
			return
		}
		d := &Doc{ds: tp.cur}
		saved, failure = d.inspectReplaceStorage(target.session, target.row.K, target.row.V, value)
	}) {
		s.pending = nil
		return i18n.T("inspectpage.no_page", "The inspected tab has no page.")
	}
	return ""
}

// Keep site strings out of hidden fields, URLs and form action names.
// The only submitted free text is a new value explicitly entered here.
const inspectStorageFieldsHTML = `<input type="hidden" name="op" value="storageedit"><input type="hidden" name="document" value="{{$.Document}}">
<input type="hidden" name="entry" value="{{.ID}}"><input type="hidden" name="revision" value="{{.Revision}}">`

const inspectStorageRowsHTML = `<tbody>{{$area := .}}{{range $i, $row := .Rows}}<tr><td class="k">{{.K}}</td><td class="v">{{.V}}{{if $area.Edits}}{{with index $area.Edits $i}}{{if not .Open}}<form class="inl" style="white-space:normal;margin-left:8px" method="post" action="about:inspect">
` + inspectStorageFieldsHTML + `
<button type="submit" class="link" name="cmd" value="edit"{{if .Busy}} disabled{{end}}>{{T "inspectstore.edit" "Edit"}}</button>
{{if .Undo}}<button type="submit" class="link" name="cmd" value="undo" data-guard{{if .Busy}} disabled{{end}}>{{T "inspectstore.undo" "Undo"}}</button>{{end}}
</form>{{end}}{{end}}{{end}}</td></tr>
{{if $area.Edits}}{{with index $area.Edits $i}}{{if .Open}}<tr><td colspan="2" style="white-space:normal;word-break:normal;overflow-wrap:anywhere">
<p class="hint">{{if .Session}}{{T "inspectstore.session" "Saving changes site data in this tab."}}{{else}}{{T "inspectstore.local" "Saving changes site data. localStorage persists across visits, even after you close Developer Tools."}}{{end}}</p>
<form class="bar" method="post" action="about:inspect">
` + inspectStorageFieldsHTML + `
<label for="storage-{{$.Document}}-{{.ID}}">{{T "inspectstore.new" "New value"}}</label>
<input id="storage-{{$.Document}}-{{.ID}}" name="storageValue" type="text" required maxlength="1024" data-filter autocomplete="off" spellcheck="false"
 style="flex:1 1 11em;min-width:0;max-width:100%;box-sizing:border-box"{{if .Busy}} disabled{{end}}>
<button type="submit" name="cmd" value="save" data-guard{{if .Busy}} disabled{{end}}>{{T "inspectstore.save" "Save"}}</button>
<button type="submit" name="cmd" value="cancel" formnovalidate{{if .Busy}} disabled{{end}}>{{T "inspectstore.cancel" "Cancel"}}</button>
</form></td></tr>{{end}}{{end}}{{end}}{{end}}</tbody>`
