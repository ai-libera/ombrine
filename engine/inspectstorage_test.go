package engine

import (
	"strings"
	"testing"

	"browser/dom"
	"browser/profile"
)

func TestInspectStorage(t *testing.T) {
	t.Parallel()
	target := loadPage(t, `<title>Storage test</title><script>
localStorage.setItem("key", "local-value");
sessionStorage.setItem("<img>", "<b>session-value</b>\u202e");
</script>`)
	tp := newInspectPage(t, fakeInspectHost{"t1": {page: target.Page}}, "tab=t1")
	waitText(t, tp, "target title", "Storage test")
	tp.do(func(d *Doc) {
		if d.ds.ipage.insp.snap.Storage != nil {
			t.Error("collected storage outside Storage view")
		}
	})
	ipAct(tp, formWith("op", "view"), nil, "view=storage")
	waitText(t, tp, "storage view", "local-value")
	text := docText(tp)
	for _, want := range []string{"localStorage (1)", "sessionStorage (1)", "<img>", "<b>session-value</b>"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in %s", want, text)
		}
	}
	if strings.ContainsRune(text, '\u202e') || hasElement(tp, func(n *dom.Node) bool {
		return n.IsHTMLElement("img") || n.IsHTMLElement("b")
	}) {
		t.Errorf("unsafe storage content: %s", text)
	}
	if u := tp.url(); !strings.Contains(u, "view=storage") || strings.Contains(u, "local-value") {
		t.Errorf("unexpected inspector URL %s", u)
	}
	// A value can change without changing the number of items.
	evalJS(target, `localStorage.setItem("key", "updated-value")`)
	waitText(t, tp, "live storage refresh", "updated-value")
	target.load("data:text/html,<p>opaque</p>")
	waitText(t, tp, "opaque origin", "Storage is unavailable")
	if text := docText(tp); strings.Contains(text, "updated-value") || strings.Contains(text, "session-value") {
		t.Errorf("stale storage after navigation: %s", text)
	}
}

func TestInspectStorageLimits(t *testing.T) {
	t.Parallel()
	target := loadPage(t, `<title>Limits</title><script>
for (let i = 0; i < 310; i++) sessionStorage.setItem(i, "x");
localStorage.setItem("big", "a".repeat(9000));
</script>`)
	tp := newInspectPage(t, fakeInspectHost{"t1": {page: target.Page}}, "tab=t1&view=storage")
	waitText(t, tp, "storage limit", "Showing the first 300 entries.")
	if text := docText(tp); !strings.Contains(text, strings.Repeat("a", inspectTextMax)+"…") || strings.Contains(text, strings.Repeat("a", inspectTextMax+1)) {
		t.Error("oversized value was not truncated")
	}
}

func TestInspectStorageEditBroadcast(t *testing.T) {
	t.Parallel()
	port, with := seServer(t)
	p := profile.OpenInMemory()
	t.Cleanup(func() { _ = p.Close() })
	u := "http://a.test:" + port
	target := seOpen(t, with(p), u+"/listen?tag=writer", "writer", "")
	same := seOpen(t, with(p), u+"/listen?tag=reader", "reader", "")
	other := seOpen(t, with(p), "http://b.test:"+port+"/listen?tag=other", "other", "")
	target.Eval(`localStorage.setItem("ink","red");sessionStorage.setItem("ink","green")`)
	seWait(t, same, "reader", 1)
	target.do(func(d *Doc) {
		for _, tc := range []struct {
			session         bool
			expected, value string
			change          bool
		}{
			{false, "missing", "yellow", false},
			{false, "red", "blue", true},
			{false, "red", "yellow", false},
			{true, "green", "red", true},
		} {
			if ok, err := d.inspectReplaceStorage(tc.session, "ink", tc.expected, tc.value); ok != tc.change || err != nil {
				t.Errorf("edit %+v: %t %v", tc, ok, err)
			}
		}
	})
	const want = "ink|red|blue|/|L|false|false|true|true"
	if got := seWait(t, same, "reader", 2); len(got) != 2 || got[1] != want {
		t.Errorf("peer events %q", got)
	}
	if got := seWait(t, target, "writer", 2); len(got) != 2 || got[0] != want || !strings.HasPrefix(got[1], "ink|green|red|/|S|") {
		t.Errorf("edited page events %q", got)
	}
	other.idle()
	if got := seEvents(other, "other"); len(got) != 0 {
		t.Errorf("other origin events %q", got)
	}
	wantJS(t, same, "localStorage.ink", "\"blue\"")
	wantJS(t, target, "sessionStorage.ink", "\"red\"")
	target.load("data:text/html,<title>Opaque</title>")
	target.do(func(d *Doc) {
		if ok, _ := d.inspectReplaceStorage(false, "ink", "blue", "yellow"); ok {
			t.Error("write in opaque origin")
		}
	})
}
