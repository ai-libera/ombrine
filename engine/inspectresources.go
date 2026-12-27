package engine

import (
	"fmt"
	"strconv"
	"strings"

	"browser/internal/i18n"
	"browser/js"
	"browser/profile"
)

// Capture the displayed partition on the target loop. Only the key and
// goroutine-safe handles cross to the worker that reads its metadata.
type inspectAppStorage struct {
	profile *profile.Profile
	key     profile.StorageKey
	memory  *memBucket
	secure  bool
}

func inspectApplication(d *Doc, s *inspectSnap) *inspectAppStorage {
	ds := d.ds
	if ds == nil || ds.unloaded || ds.parent != nil || ds.org.IsOpaque() || agentInternal(ds) {
		return nil
	}
	cookies := inspectStorageArea{Name: "document.cookie", Available: true}
	if jar := ds.cookieJar(); jar != nil && ds.url != nil && (ds.url.Scheme == "http" || ds.url.Scheme == "https") {
		for _, name := range jar.InspectDocumentCookieNames(ds.url, ds.url, ds.url) {
			cookies.add(name, "••••")
		}
	}
	s.Storage = append(s.Storage, cookies)
	for n, i := ds.doc.FirstChild, 0; n != nil && i < 10000; n, i = n.NextInTree(&ds.doc.Node), i+1 {
		if n.IsHTMLElement("link") && strings.EqualFold(strings.TrimSpace(n.GetAttr("rel")), "manifest") {
			s.Storage = append(s.Storage, inspectStorageArea{Name: "Web App Manifest", Available: true, Count: 1, Rows: []inspectKV{{"href", inspectText(n.GetAttr("href"), 2048)}}})
			break
		}
		if n.IsHTMLElement("body") {
			break
		}
	}
	key, memKey, ok := (&host{ds: ds}).storageKey()
	if !ok {
		return nil
	}
	q := &inspectAppStorage{secure: ds.isSecureContext()}
	if prof := ds.p.cfg.Profile; prof != nil && key.TopSite != "" {
		q.profile, q.key = prof, key
	} else if buckets := ds.p.buckets; buckets != nil {
		buckets.mu.Lock()
		q.memory = buckets.m[memKey]
		buckets.mu.Unlock()
	}
	return q
}

func (a *inspectStorageArea) add(k, v string) {
	a.Count++
	if len(a.Rows) < inspectMaxRows {
		a.Rows = append(a.Rows, inspectKV{inspectText(k, 512), inspectText(v, 512)})
	}
}

func (q *inspectAppStorage) snapshot() (out []inspectStorageArea) {
	var data profile.BucketMetadata
	if q.profile != nil {
		data = q.profile.InspectStorage(q.key, q.secure)
	} else if q.memory != nil {
		data.Databases = q.memory.IndexedDB().InspectDatabases()
		if q.secure {
			data.Caches, data.CacheErr = q.memory.CacheStorage().InspectNames()
		}
	}
	idb := inspectStorageArea{Name: "IndexedDB", Available: true}
	for _, db := range data.Databases {
		if len(idb.Databases) < inspectMaxRows {
			idb.Databases = append(idb.Databases, inspectDBLabel(db.Name, db.Version))
		}
		idb.add(db.Name, fmt.Sprintf("v%d", db.Version))
	}
	out = append(out, idb)
	if !q.secure {
		return out
	}
	caches := inspectStorageArea{Name: "Cache Storage", Available: data.CacheErr == nil}
	for _, name := range data.Caches {
		caches.add(name, "")
	}
	out = append(out, caches)
	if q.profile != nil {
		a := inspectStorageArea{Name: "Service Worker", Available: data.WorkerErr == nil}
		for _, reg := range data.Workers {
			v := reg.Active
			if v == nil {
				v = reg.Waiting
			}
			if v != nil {
				a.add(reg.Scope, v.ScriptURL)
			}
		}
		out = append(out, a)
	}
	return out
}

type inspectMemory struct {
	JS, DOM, Nodes, Images, Fonts, Sources int64
}

func inspectMemoryUsage(ds *docState) inspectMemory {
	p := ds.p
	m := inspectMemory{Images: p.mem.imgBytes.Load(), Fonts: p.mem.fontBytes.Load(), Sources: int64(ds.sources.bytes)}
	m.DOM, m.Nodes = p.domBudget.Usage()
	if rt := scriptRuntime(ds); rt != nil {
		m.JS = rt.MemoryUsage()
	}
	return m
}

type inspectMemoryRow struct {
	Name, Value, Change string
	Share               int
}

func (m inspectMemory) rows(base *inspectMemory) []inspectMemoryRow {
	var rows []inspectMemoryRow
	has := base != nil
	if !has {
		base = &inspectMemory{}
	}
	peak := max(1, m.JS, m.DOM, m.Images, m.Fonts, m.Sources)
	add := func(name string, v, b int64) {
		row := inspectMemoryRow{Name: name, Value: inspectSize(v), Share: int(v * 100 / peak)}
		if has {
			row.Change = "+" + inspectSize(v-b)
			if v < b {
				row.Change = "−" + inspectSize(b-v)
			}
		}
		rows = append(rows, row)
	}
	add("JavaScript", m.JS, base.JS)
	add("DOM", m.DOM, base.DOM)
	add(i18n.T("inspectpage.t_images", "Images"), m.Images, base.Images)
	add(i18n.T("inspectpage.t_fonts", "Fonts"), m.Fonts, base.Fonts)
	add(i18n.T("inspectpage.sources", "Sources"), m.Sources, base.Sources)
	nodes := inspectMemoryRow{Name: i18n.T("inspectpage.nodes", "DOM nodes"), Value: strconv.FormatInt(m.Nodes, 10)}
	if has {
		nodes.Change = fmt.Sprintf("%+d", m.Nodes-base.Nodes)
	}
	return append(rows, nodes)
}

func (inspectPageData) HeapBufferSize(n int64) string {
	return strings.Replace(inspectSize(n), ".0 ", " ", 1)
}

const inspectMemoryHTML = `
{{if eq .View "memory"}}<section id="memory">
<form class="bar" method="post" action="about:inspect"><input type="hidden" name="op" value="memory"><input type="hidden" name="document" value="{{.Document}}">
{{if .JS}}<button type="submit" name="cmd" value="heap">{{T "inspectpage.heap" "Heap snapshot"}}</button>{{end}}
<button type="submit" name="cmd" value="baseline">{{T "inspectpage.baseline" "Set baseline"}}</button>
<button type="submit" name="cmd" value="clear">{{T "inspectpage.clear" "Clear"}}</button>
<span class="note">{{T "inspectpage.estimates" "Live estimates. JavaScript covers the top document."}}</span></form>
<form class="bar" method="post" action="about:inspect"><input type="hidden" name="op" value="engine"><input type="hidden" name="document" value="{{.Document}}">
<button type="submit" name="tool" value="gc">{{T "inspectpage.gc" "Garbage collection"}}</button>
<button type="submit" name="tool" value="budgets">{{T "inspectpage.budgets" "Resource budgets"}}</button></form>
<table class="net"><thead><tr><th>{{T "inspectpage.k_type" "Type"}}</th><th>{{T "inspectpage.k_size" "Size"}}</th><th>Δ</th><th style="width:40%"></th></tr></thead><tbody>
{{range .Memory}}<tr><td>{{.Name}}</td><td>{{.Value}}</td><td>{{.Change}}</td><td>{{if .Share}}<div class="track"><div class="span" style="left:0;width:{{.Share}}%"></div></div>{{end}}</td></tr>{{end}}</tbody></table>
{{with .Heap}}<section class="detail"><h2>{{T "inspectpage.heap" "Heap snapshot"}} · {{$.HeapSize}}</h2>
{{if not .Complete}}<p class="warn">{{T "inspectpage.partial" "Partial snapshot. Counts are lower bounds."}}</p>{{end}}
<table class="kv"><tr><td class="k">Object</td><td>{{.Objects}}</td></tr><tr><td class="k">Array</td><td>{{.Arrays}}</td></tr><tr><td class="k">Function</td><td>{{.Functions}}</td></tr><tr><td class="k">String</td><td>{{.Strings}}</td></tr></table>
<h3>{{T "inspectheap.paths" "Buffer paths"}}</h3>
<p class="note">{{T "inspectheap.sample" "Sample from selected globals. Other references are omitted. Sizes may overlap and do not measure total retained memory."}}</p>
{{range .Buffers}}<div style="overflow-wrap:anywhere"><code>{{.Path}}</code> → <code>{{.Type}}</code> → <span title="{{.Bytes}} B">{{$.HeapBufferSize .Bytes}}</span></div>
{{else}}<p>{{T "inspectheap.none" "No buffers in this sample."}}</p>{{end}}</section>{{end}}
</section>{{end}}`

// Capture only on an explicit request. Avoid retaining the runtime or
// walking its heap on every tick.
func (p *Page) inspectHeap(st *inspectDoc, tgt InspectTarget) {
	if st.heapBusy || tgt == nil || !st.snap.Answered || !st.snap.Scripting || st.snap.Internal {
		return
	}
	tp, gen, ds, revision := tgt.Page(), st.snap.gen, p.cur, st.document
	visits := st.snap.inspectEpoch
	if tp == nil || tp != st.snap.page || gen == 0 || tp.inspectEpoch.Load() != visits {
		return
	}
	st.heapRequest++
	request := st.heapRequest
	st.heapBusy = tp.postGen("internal-page", gen, func() {
		var result *js.HeapSummary
		if tp.cur != nil && tp.cur.gen == gen && tp.inspectEpoch.Load() == visits && !agentInternal(tp.cur) {
			if rt := scriptRuntime(tp.cur); rt != nil {
				h := rt.DebugHeap()
				result = &h
			}
		}
		ds.post("internal-page", func() {
			if ds.channelOK() && ds.ipage.insp == st && st.document == revision && st.heapBusy && st.heapRequest == request {
				st.heapBusy = false
				if result != nil {
					st.heap = result
					ds.inspectRender(true)
				}
			}
		})
	})
}
