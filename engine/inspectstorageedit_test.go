package engine

import (
	"net/url"
	"strconv"
	"strings"
	"testing"

	"browser/dom"
	"browser/platform"
	"browser/profile"
)

// All writes in these tests go to a fresh in-memory profile.
func inspectStoreFixture(t *testing.T) (target, peer, tp *testPage) {
	t.Helper()
	prof := profile.OpenInMemory()
	t.Cleanup(func() { _ = prof.Close() })
	target = inspectEngineTarget(t, `<title>Storage editor</title>`, withProfile(prof))
	peer = newWebPage(t, withProfile(prof))
	peer.load(target.url())
	inspectStoreSet(t, target, false, "local-value")
	inspectStoreSet(t, target, true, "session-value")
	tp = newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=storage")
	waitText(t, tp, "storage editor", "session-value")
	return target, peer, tp
}

func inspectStoreSet(t *testing.T, target *testPage, session bool, value string) {
	t.Helper()
	target.do(func(d *Doc) {
		if err := d.AgentSetStorage(session, "paint-key", &value); err != nil {
			t.Error(err)
		}
	})
}

func inspectStoreCheck(t *testing.T, target *testPage, local, session string) {
	t.Helper()
	target.do(func(d *Doc) {
		for _, tc := range []struct {
			session bool
			want    string
		}{{false, local}, {true, session}} {
			rows, err := d.AgentStorage(tc.session)
			if err != nil || len(rows) != 1 || rows[0] != [2]string{"paint-key", tc.want} {
				t.Errorf("session=%t, want %q, got %v (%v)", tc.session, tc.want, rows, err)
			}
		}
	})
}

func inspectStoreForm(t *testing.T, tp *testPage, session bool) func(*dom.Node) bool {
	t.Helper()
	var id string
	tp.do(func(d *Doc) {
		for n, e := range d.ds.ipage.insp.storageEdit.rows {
			if e.session == session && e.row.K == "paint-key" {
				id = strconv.FormatUint(n, 10)
			}
		}
	})
	if id == "" {
		t.Fatal("missing row handle")
	}
	return allOf(formWith("op", "storageedit"), formWith("entry", id))
}

func inspectStoreReceipt(t *testing.T, tp *testPage, undo bool, want string) {
	t.Helper()
	tp.waitFor("updated storage row", func(d *Doc) bool {
		present := findForm(d, allOf(formWith("op", "storageedit"), formWith("cmd", "undo"))) != nil
		return d.ds.ipage.insp.storageEdit.pending == nil && present == undo && strings.Contains(d.Document().Body().TextContent(), want)
	})
}

func TestInspectStorageEditUI(t *testing.T) {
	t.Parallel()
	target, _, tp := inspectStoreFixture(t)
	tp.SendInput(platform.ResizeEvent{W: 360, H: 720})
	tp.idle()
	const edited = `<i>Ultramarine</i> & "ink"`
	for _, session := range []bool{false, true} {
		form := inspectStoreForm(t, tp, session)
		ipAct(tp, form, nil, "cmd=edit")
		if session {
			waitText(t, tp, "session scope", "Saving changes site data in this tab")
		} else {
			waitText(t, tp, "persistence note", "localStorage persists across visits")
		}
		tp.do(func(d *Doc) {
			f := findForm(d, form)
			fields, _ := channelValues(formData(f, nil))
			if !fields.Has("storageValue") || fields.Get("storageValue") != "" || strings.Contains(fields.Encode(), "paint-key") || strings.Contains(fields.Encode(), "-value") {
				t.Errorf("unexpected form data: %v", fields)
			}
			for _, c := range f.FormElements() {
				if c.GetAttr("type") == "hidden" {
					continue
				}
				box, ok := d.Layout().BorderBox(c)
				if !ok || box.Min.X < 0 || box.Max.X > 360 || box.W() <= 0 {
					t.Errorf("storage control %q outside narrow panel: %v", c.GetAttr("name"), box)
				}
			}
			setControls(f, map[string]string{"storageValue": "draft"})
			d.ds.consumeActivation()
			for _, c := range f.FormElements() {
				if c.GetAttr("value") == "save" {
					if !c.HasAttribute("data-guard") {
						t.Error("save lacks an input guard")
					}
					d.ds.ipageSubmit(f, c)
				}
			}
		})
		tp.idle()
		ipAct(tp, form, nil, "") // no explicit command
		ipAct(tp, form, map[string]string{"storageValue": "   "}, "cmd=save")
		waitText(t, tp, "blank rejected", "Enter a nonempty line")
		inspectStoreCheck(t, target, "local-value", "session-value")
		ipAct(tp, form, map[string]string{"storageValue": edited}, "cmd=save")
		inspectStoreReceipt(t, tp, true, edited)
		if session {
			inspectStoreCheck(t, target, "local-value", edited)
		} else {
			inspectStoreCheck(t, target, edited, "session-value")
		}
		if u := tp.url(); strings.Contains(u, "paint-key") || strings.Contains(u, "Ultramarine") || strings.Contains(u, "storageValue") {
			t.Errorf("site data in inspector URL: %q", u)
		}
		if hasElement(tp, func(n *dom.Node) bool { return n.IsHTMLElement("i") }) {
			t.Error("stored value became markup")
		}
		ipAct(tp, inspectStoreForm(t, tp, session), nil, "cmd=undo")
		old := "local-value"
		if session {
			old = "session-value"
		}
		inspectStoreReceipt(t, tp, false, old)
		inspectStoreCheck(t, target, "local-value", "session-value")
	}
}

func TestInspectStorageEditStale(t *testing.T) {
	t.Parallel()
	target, peer, tp := inspectStoreFixture(t)
	for _, cmd := range []string{"save", "undo"} {
		form := inspectStoreForm(t, tp, false)
		ipAct(tp, form, nil, "cmd=edit")
		waitText(t, tp, "new value field", "New value")
		if cmd == "undo" {
			ipAct(tp, form, map[string]string{"storageValue": "saved"}, "cmd=save")
			inspectStoreReceipt(t, tp, true, "saved")
			form = inspectStoreForm(t, tp, false)
		}
		// Another tab writes while the target cannot refresh its snapshot.
		resume := holdInspectTarget(t, target)
		want := "peer-before-" + cmd
		inspectStoreSet(t, peer, false, want)
		ipAct(tp, form, map[string]string{"storageValue": "unused"}, "cmd="+cmd)
		resume()
		waitText(t, tp, "stale write refused", "The entry changed")
		inspectStoreReceipt(t, tp, false, want)
		inspectStoreCheck(t, target, want, "session-value")
	}
	// A later write of the same string by the site is a new entry for
	// Undo purposes when we have already seen the intervening edit.
	form := inspectStoreForm(t, tp, false)
	ipAct(tp, form, nil, "cmd=edit")
	ipAct(tp, form, map[string]string{"storageValue": "restored"}, "cmd=save")
	inspectStoreReceipt(t, tp, true, "restored")
	for _, v := range []string{"intervening", "restored"} {
		inspectStoreSet(t, peer, false, v)
		tp.do(func(d *Doc) { d.ds.inspectSnapshot(true) })
		inspectStoreReceipt(t, tp, false, v)
	}
}

func TestInspectStorageEditSelection(t *testing.T) {
	t.Parallel()
	target, _, tp := inspectStoreFixture(t)
	local, session := inspectStoreForm(t, tp, false), inspectStoreForm(t, tp, true)
	ipAct(tp, local, nil, "cmd=edit")
	var old url.Values
	tp.do(func(d *Doc) {
		old, _ = channelValues(formData(findForm(d, local), nil))
		old.Set("cmd", "save")
		old.Set("storageValue", "retired")
	})
	ipAct(tp, session, nil, "cmd=edit")
	tp.do(func(d *Doc) {
		d.ds.ipageRun(old, false, nil)
		q, _ := channelValues(formData(findForm(d, session), nil))
		q.Set("cmd", "save")
		q.Set("storageValue", "retired")
		q.Set("document", "0")
		d.ds.ipageRun(q, false, nil)
		if d.ds.ipage.insp.storageEdit.pending != nil {
			t.Error("accepted a retired form")
		}
	})
	ipAct(tp, session, nil, "cmd=cancel")
	if strings.Contains(docText(tp), "New value") {
		t.Error("cancel did not dismiss editor")
	}
	inspectStoreCheck(t, target, "local-value", "session-value")
	ipAct(tp, local, nil, "cmd=edit")
	resume := holdInspectTarget(t, target)
	ipAct(tp, local, map[string]string{"storageValue": "queued"}, "cmd=save")
	ipAct(tp, formWith("op", "view"), nil, "view=application")
	resume()
	target.idle()
	inspectStoreCheck(t, target, "local-value", "session-value")
	tp.do(func(d *Doc) {
		s := &d.ds.ipage.insp.storageEdit
		if s.pending != nil || s.rows != nil || findForm(d, formWith("op", "storageedit")) != nil {
			t.Error("Storage controls leaked into Application")
		}
	})
}

func TestInspectStorageEditBounds(t *testing.T) {
	t.Parallel()
	target := inspectEngineTarget(t, `<title>Bounds</title>`)
	target.do(func(d *Doc) {
		for k, v := range map[string]string{
			"ordinary": "visible", "same": "first", "sa\u202eme": "second", "": "empty key", " key": "padded",
			"lines": "one\ntwo", "tab": "a\tb", "hidden": "a\u200bb", "bidi": "a\u202eb",
			"long": strings.Repeat("x", inspectStorageValueBytes+1), "cut": strings.Repeat("a", inspectTextMax+1),
			strings.Repeat("k", inspectStorageKeyBytes+1): "long key",
		} {
			if err := d.AgentSetStorage(false, k, &v); err != nil {
				t.Error(err)
			}
		}
	})
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=storage")
	waitText(t, tp, "storage bounds", "visible")
	tp.do(func(d *Doc) {
		rows := d.ds.ipage.insp.storageEdit.rows
		if len(rows) != 1 {
			t.Errorf("%d editable rows, want 1", len(rows))
		}
		for _, e := range rows {
			if e.row.K != "ordinary" {
				t.Errorf("offered an ambiguous or clipped row %.20q", e.row.K)
			}
		}
	})
}
