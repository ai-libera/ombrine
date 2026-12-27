package engine

import (
	"net/url"
	"strconv"
	"strings"
	"testing"

	"browser/dom"
	"browser/profile"
)

func TestInspectIDB(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"memory", "profile"} {
		t.Run(name, func(t *testing.T) {
			var prof *profile.Profile
			if name == "profile" {
				prof = profile.OpenInMemory()
				t.Cleanup(func() { _ = prof.Close() })
			}
			target := inspectEngineTarget(t, `<script>
function save(ink) {
 const req = indexedDB.open('inks', 1);
 req.onupgradeneeded = () => req.result.createObjectStore('samples', {keyPath: 'number'});
 req.onsuccess = () => {
  const db = req.result;
  const tx = db.transaction('samples', 'readwrite');
  tx.objectStore('samples').put({number: 6, ink: ink, label: '<i>six</i>'});
  tx.objectStore('samples').put({number: 7, data: 'x'.repeat(40000)});
  tx.oncomplete = () => { db.close(); document.body.setAttribute('data-ok', ink); };
 };
}
save('#76364a');
</script><body></body>`, func(c *Config) { c.Profile = prof })
			waitStored := func(ink string) {
				t.Helper()
				target.waitFor("saved record", func(d *Doc) bool {
					return d.Document().Body().GetAttr("data-ok") == ink
				})
			}
			waitStored("#76364a")
			tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=application")
			waitText(t, tp, "database", "inks · v1")
			act := func(cmd string) { t.Helper(); ipAct(tp, formWith("op", "inspectdb"), nil, cmd) }
			if strings.Contains(docText(tp), "samples") {
				t.Error("stores opened without a selection")
			}
			act("database=0")
			waitText(t, tp, "object store", "samples")
			if strings.Contains(docText(tp), "#76364a") {
				t.Error("records opened before store selection")
			}
			var stale url.Values
			tp.do(func(d *Doc) {
				st := d.ds.ipage.insp
				stale = url.Values{"op": {"inspectdb"}, "store": {"0"}, "document": {strconv.FormatUint(st.document, 10)},
					"revision": {strconv.FormatUint(st.databases.Revision, 10)}}
			})
			act("store=0")
			waitText(t, tp, "snapshot", "#76364a")
			waitText(t, tp, "partial snapshot", "Partial snapshot.")
			waitText(t, tp, "large record", "No preview")
			if hasElement(tp, func(n *dom.Node) bool { return n.IsHTMLElement("i") }) {
				t.Error("record became inspector markup")
			}
			tp.do(func(d *Doc) {
				v := d.ds.ipage.insp.databases.Result
				if v == nil || len(v.Rows) != 2 || v.Rows[0].K != "6" || !strings.Contains(v.Rows[0].V, "number") || v.Rows[1].K != "7" {
					t.Errorf("unexpected record snapshot %+v", v)
				}
			})
			target.Eval(`save('#123456')`)
			waitStored("#123456")
			tp.do(func(d *Doc) {
				d.ds.ipageRun(stale, false, nil)
				if d.ds.ipage.insp.databases.pending != nil {
					t.Error("stale store selection accepted")
				}
				d.ds.inspectSnapshot(true)
			})
			tp.waitFor("refresh of Application listing", func(d *Doc) bool { return !d.ds.ipage.insp.snapBusy })
			if text := docText(tp); strings.Contains(text, "#123456") || !strings.Contains(text, "#76364a") {
				t.Error("metadata refresh read records again")
			}
			act("cmd=refresh")
			waitText(t, tp, "explicit refresh", "#123456")
			if u := tp.url(); strings.Contains(u, "inks") || strings.Contains(u, "samples") || strings.Contains(u, "123456") {
				t.Errorf("IndexedDB data in URL %q", u)
			}
			act("cmd=close")
			if strings.Contains(docText(tp), "#123456") {
				t.Error("retained closed snapshot")
			}
			act("database=0")
			waitText(t, tp, "reopen", "samples")
			act("store=0")
			waitText(t, tp, "record again", "#123456")
			target.load("data:text/html,<title>Replacement</title>")
			waitText(t, tp, "new page", "Storage is unavailable")
			tp.do(func(d *Doc) {
				v := &d.ds.ipage.insp.databases
				if v.pending != nil || v.Result != nil || len(v.Databases) != 0 {
					t.Error("record data crossed navigation")
				}
			})
		})
	}
}

func TestInspectIDBSelection(t *testing.T) {
	t.Parallel()
	a, b := inspectDBLabel("alpha", 1), inspectDBLabel("beta", 2)
	if inspectDBLabel("a\u202eb", 1).Readable || inspectDBLabel(strings.Repeat("x", 513), 1).Readable ||
		!inspectDBLabel("", 1).Readable || inspectDBLabel("", 1).Label() != `""` {
		t.Fatal("unsafe or empty name handling")
	}
	panel := &inspectDBPanel{Revision: 2, Databases: []inspectDBName{a, b}}
	pending := &inspectDBRequest{db: a}
	panel.pending = pending
	panel.publish(inspectSnap{Storage: []inspectStorageArea{{Name: "IndexedDB", Databases: []inspectDBName{b}}}}, &inspectDBResult{request: pending})
	if panel.pending != nil || panel.Result != nil || panel.Revision <= 2 || len(panel.Databases) != 1 {
		t.Error("changed database list retained a stale read")
	}
}
