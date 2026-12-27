package engine

import (
	"net/url"
	"slices"
	"strconv"
	"strings"

	"browser/internal/i18n"
)

// Only exact, short names can become lookup keys. An elided display name
// never selects a different database. Forms use indices into this list.
type inspectDBName struct {
	Name     string
	Version  uint64
	Readable bool
}

func inspectDBLabel(raw string, version uint64) inspectDBName {
	name := inspectText(raw, 512)
	return inspectDBName{Name: strings.Clone(name), Version: version, Readable: name == raw && len(raw) <= 512}
}

func (n inspectDBName) Label() string {
	if strings.TrimSpace(n.Name) == n.Name && n.Name != "" && !strings.ContainsAny(n.Name, "\n\t") {
		return n.Name
	}
	return strconv.Quote(n.Name)
}

// A request is immutable. It is serviced off the target loop as part of
// the next ordinary Application snapshot. Never poll record contents.
type inspectDBRequest struct {
	page  *Page
	gen   uint64
	db    inspectDBName
	store *string // nil lists stores. The empty string is a valid name.
}

type inspectDBResult struct {
	request           *inspectDBRequest
	Database          string
	Stores            []inspectDBName
	Store             string
	Selected, Partial bool
	Rows              []inspectKV
	Note              string
}

type inspectDBPanel struct {
	Revision  uint64
	Databases []inspectDBName
	Result    *inspectDBResult
	pending   *inspectDBRequest
}

func (v *inspectDBPanel) Loading() bool { return v.pending != nil }

func (v *inspectDBPanel) leave() {
	if v.pending != nil || v.Result != nil || len(v.Databases) != 0 {
		*v = inspectDBPanel{Revision: v.Revision + 1}
	}
}

// A changed listing retires stale row numbers and the previous result.
// Publish a read only to the same selection that started it.
func (v *inspectDBPanel) publish(s inspectSnap, response *inspectDBResult) {
	var list []inspectDBName
	for _, area := range s.Storage {
		if area.Name == "IndexedDB" {
			list = area.Databases
			break
		}
	}
	if !slices.Equal(v.Databases, list) {
		*v = inspectDBPanel{Revision: v.Revision + 1, Databases: list}
		return
	}
	if response != nil && v.pending != nil && response.request == v.pending {
		v.pending = nil
		v.Result = response
		v.Revision++
	}
}

func (st *inspectDoc) databaseAction(q, view url.Values) {
	v := &st.databases
	if inspectViewName(view) != "application" || st.snap.View != "application" || !st.snap.currentDocument() ||
		q.Get("document") != strconv.FormatUint(st.document, 10) || v.Loading() ||
		q.Get("revision") != strconv.FormatUint(v.Revision, 10) {
		return
	}
	request := &inspectDBRequest{page: st.snap.page, gen: st.snap.gen}
	switch {
	case q.Has("database"):
		i, err := strconv.Atoi(q.Get("database"))
		if err != nil || i < 0 || i >= len(v.Databases) || !v.Databases[i].Readable {
			return
		}
		request.db = v.Databases[i]
	case v.Result == nil:
		return
	case q.Has("store"):
		i, err := strconv.Atoi(q.Get("store"))
		if err != nil || i < 0 || i >= len(v.Result.Stores) || !v.Result.Stores[i].Readable {
			return
		}
		request.db = v.Result.request.db
		name := v.Result.Stores[i].Name
		request.store = &name
	case q.Get("cmd") == "refresh":
		*request = *v.Result.request
	case q.Get("cmd") == "close":
		v.Result = nil
		v.Revision++
		return
	default:
		return
	}
	v.pending = request
	v.Result = nil
	v.Revision++
}

func inspectDBUnavailable() string {
	return i18n.T("inspectdb.unavailable", "This database or store is no longer available. Refresh the list and try again.")
}

const inspectDBHTML = `
{{with $.Databases}}
<form action="about:inspect" method="post" class="dbview">
<input type="hidden" name="op" value="inspectdb"><input type="hidden" name="document" value="{{$.Document}}">
<input type="hidden" name="revision" value="{{.Revision}}">
<div class="bar">{{range $i, $db:=.Databases}}
<button type="submit" name="database" value="{{$i}}"{{if or (not $db.Readable) $.Databases.Loading}} disabled{{end}}>{{$db.Label}} · v{{$db.Version}}</button>
{{end}}</div>
{{if .Loading}}<p class="note">{{T "common.loading" "Loading…"}}</p>
{{else if .Result}}{{with .Result}}
<div class="bar"><strong>{{.Database}}</strong>
<button type="submit" name="cmd" value="refresh">{{T "inspectdb.refresh" "Refresh snapshot"}}</button>
<button type="submit" name="cmd" value="close">{{T "inspectdb.close" "Close snapshot"}}</button></div>
{{if .Note}}<p class="note">{{.Note}}</p>{{else}}
<div class="bar"><strong>{{T "inspectdb.stores" "Object stores"}}</strong>
{{range $i, $store:=.Stores}}<button type="submit" name="store" value="{{$i}}"{{if not $store.Readable}} disabled{{end}}{{if and $.Databases.Result.Selected (eq $store.Label $.Databases.Result.Store)}} aria-pressed="true"{{end}}>{{$store.Label}}</button>
{{else}}<span class="note">{{T "inspectpage.storage_empty" "No entries."}}</span>{{end}}</div>
{{if .Selected}}
<p class="hint">{{T "inspectdb.snapshot" "Read-only snapshot of committed records. Refresh to see changes."}}</p>
<table class="net kv" aria-label="{{.Store}}"><thead><tr><th>{{T "inspectpage.storage_key" "Key"}}</th><th>{{T "inspectpage.storage_value" "Value"}}</th></tr></thead>
<tbody>{{range .Rows}}<tr><td class="k"><code>{{.K}}</code></td><td class="v"><pre>{{.V}}</pre></td></tr>
{{else}}<tr><td colspan="2">{{T "inspectpage.storage_empty" "No entries."}}</td></tr>{{end}}</tbody></table>
{{end}}
{{if .Partial}}<p class="warn">{{T "inspectdb.limited" "Partial snapshot. The viewer limits store names, record sizes and the number of records."}}</p>{{end}}
{{end}}
{{end}}{{end}}
</form>
{{end}}
`

const inspectDBCSS = `
.dbview button,.dbview strong,.dbview pre,.dbview code{max-width:100%;overflow-wrap:anywhere;white-space:pre-wrap}
.dbview pre{margin:0;font:inherit}
.dbview [aria-pressed=true]{border-color:#477ba4;box-shadow:inset 0 -2px #477ba4}
`
