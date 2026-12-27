package engine

import (
	"strings"
	"testing"
)

func TestInspectApplication(t *testing.T) {
	t.Parallel()
	srv := newServer(t, map[string]string{"/p": `<!doctype html><link rel="manifest" href="/manifest.webmanifest"><title>Resources</title>
 <script>document.cookie="cart-sample=sample-cookie-value; Path=/";
 indexedDB.open("my-app", 7); caches.open("my-cache");</script>`})
	target := newWebPage(t)
	target.load(srv.URL + "/p")
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=application")
	for _, text := range []string{"manifest.webmanifest", "my-app", "v7", "my-cache", "cart-sample", "••••"} {
		waitText(t, tp, text, text)
	}
	if strings.Contains(docText(tp), "sample-cookie-value") {
		t.Error("Application revealed a cookie value")
	}
	target.load("data:text/html,<title>Opaque</title>")
	waitText(t, tp, "unavailable", "Storage is unavailable")
	if strings.Contains(docText(tp), "my-app") {
		t.Fatal("application data persisted after navigation")
	}
}

func TestInspectMemory(t *testing.T) {
	t.Parallel()
	target := loadPage(t, "<main></main>")
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=memory")
	waitText(t, tp, "memory snapshot", "DOM nodes")
	ipAct(tp, formWith("op", "memory"), nil, "cmd=heap")
	waitText(t, tp, "heap snapshot", "Function")
	ipAct(tp, formWith("op", "memory"), nil, "cmd=baseline")
	waitText(t, tp, "baseline", "+0")
	target.Eval("for(let i=0;i<100;i++)document.body.appendChild(document.createElement('span'))")
	tp.waitFor("changed count", func(d *Doc) bool {
		st := d.ds.ipage.insp
		return st.baseline != nil && st.snap.Memory != nil && st.snap.Memory.Nodes > st.baseline.Nodes
	})
	ipAct(tp, formWith("op", "memory"), nil, "cmd=clear")
	if strings.Contains(docText(tp), "+0 B") {
		t.Fatal("baseline still present")
	}
}
