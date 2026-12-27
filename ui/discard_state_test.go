package ui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"browser/engine"
	"browser/html"
	"browser/webapi"
)

func TestDiscardFidelity(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<!doctype html><title>Fixture</title>
 <input id="clear" value="default"><input id="check" type="checkbox">
 <input id="range" type="range"><select id="sel"><option>A<option>B</select>
 <form autocomplete="on"><textarea id="draft" name="draft"></textarea></form>
 <div style="height:4000px"></div>
 <script>if(history.state && history.state.step===3) document.title="Recovered"</script>`)
	}))
	defer srv.Close()
	for _, script := range []bool{false, true} {
		t.Run(fmt.Sprintf("script=%v", script), func(t *testing.T) {
			h := startTabs(t, Config{Home: srv.URL + "/"}, false)
			h.waitFor("loaded", func() bool { return tabTitle(h.b.cur()) == "Fixture" && !h.b.cur().loading })
			var x *tab
			h.on(func() { x = h.b.cur() })
			if script {
				x.page.Eval("history.replaceState({step:3},'');document.title='Saved'")
				h.waitFor("history", func() bool { return tabTitle(x) == "Saved" })
			}
			doc(t, x, func(d *engine.Doc) {
				byID(d, "clear").SetValue("")
				byID(d, "draft").SetValue("unsent note")
				byID(d, "check").SetChecked(true)
				byID(d, "range").SetValue("71")
				byID(d, "sel").SetSelectedIndex(1)
				d.TextScrollTo(1250)
			})
			h.on(func() { h.b.newTab(srv.URL + "/next") })
			h.waitFor("background", func() bool { return h.b.cur() != x && !h.b.cur().loading })
			h.on(func() { h.b.discardTab(x) })
			h.waitFor("discard", func() bool { return !x.x.checking })
			h.on(func() {
				if x.x.disc == nil {
					t.Error("discard refused")
				}
				h.b.cfg.Scripting = script
				h.b.switchTab(h.b.tabIndex(x))
			})
			h.waitFor("reload", func() bool { return !x.loading })
			waitUntil(t, "checkbox restored", func() bool {
				var checked bool
				doc(t, x, func(d *engine.Doc) { checked = byID(d, "check").Checked() })
				return checked
			})
			doc(t, x, func(d *engine.Doc) {
				_, y := d.Scroll()
				for name, ok := range map[string]bool{"draft": byID(d, "draft").Value() == "unsent note", "scroll": y == 1250, "clear": byID(d, "clear").Value() == "", "range": byID(d, "range").Value() == "71", "select": byID(d, "sel").SelectedIndex() == 1} {
					if !ok {
						t.Errorf("lost %s (scroll %g)", name, y)
					}
				}
			})
			doc(t, x, func(d *engine.Doc) {
				if script && d.Document().Title() != "Recovered" {
					t.Errorf("lost history.state, document title %q", d.Document().Title())
				}
			})
		})
	}
}

func scanFixture(t *testing.T, markup string) discardScan {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(markup), html.ParseOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var scan discardScan
	if !scan.scan(doc, false) {
		t.Fatal("scan failed")
	}
	return scan
}

func TestDiscardProtectedControls(t *testing.T) {
	for _, markup := range []string{
		`<input type=password>`, `<textarea></textarea>`, `<input autocomplete=" OFF " type=checkbox>`,
		`<form autocomplete=off><input type=checkbox></form>`,
		`<form id=f autocomplete=OFF></form><input type=checkbox form=f>`,
		`<input type=checkbox autocomplete="section-a cc-number">`,
	} {
		scan := scanFixture(t, markup)
		n := scan.controls[0]
		if n.InputType() == "checkbox" {
			n.SetChecked(true)
		} else {
			n.SetValue("draft")
		}
		var st discardState
		if st.captureControls(scan.controls, false) || len(st.controls) != 0 {
			t.Errorf("captured %s", markup)
		}
	}
	scan := scanFixture(t, `<input type=checkbox>`)
	scan.controls[0].SetChecked(true)
	var st discardState
	if st.captureControls(scan.controls, true) || len(st.controls) != 0 {
		t.Error("private form stored")
	}
	scan = scanFixture(t, `<input type=file>`)
	n := scan.controls[0]
	if err := webapi.SetInputFiles(n, []webapi.FormFile{{Name: "draft.txt"}}); err != nil {
		t.Fatal(err)
	}
	if scan.scan(n.OwnerDocument, false) {
		t.Error("file selection discarded")
	}
}

func TestDiscardControlLimits(t *testing.T) {
	for _, markup := range []string{
		strings.Repeat("<input type=checkbox>", maxSavedControls+1),
		strings.Repeat(`<input type=checkbox name="`+strings.Repeat("x", 200)+`">`, 400),
	} {
		scan := scanFixture(t, markup)
		for _, n := range scan.controls {
			n.SetChecked(true)
		}
		var st discardState
		if st.captureControls(scan.controls, false) {
			t.Error("accepted a partial snapshot")
		}
	}
	scan := scanFixture(t, `<input type=password>`)
	scan.nodes = maxStateNodes
	if scan.scan(scan.controls[0].OwnerDocument, false) {
		t.Error("accepted incomplete walk")
	}
}

func TestDiscardRestoreIdentity(t *testing.T) {
	scan := scanFixture(t, `<input id=c type=checkbox name=x><textarea>before</textarea>`)
	scan.controls[0].SetChecked(true)
	scan.controls[1].SetValue("")
	var st discardState
	if !st.captureControls(scan.controls, false) {
		t.Fatal("capture refused")
	}
	for _, attrs := range []string{`id=b`, `id=c autocomplete=off`, `id=c form=f`} {
		target := scanFixture(t, `<input type=checkbox name=x `+attrs+`><textarea>before</textarea><form id=f></form>`)
		target.controls[1].SetValue("newer")
		st.applyControls(target.controls)
		if target.controls[0].Checked() || target.controls[1].Value() != "newer" {
			t.Errorf("overwrote %s", attrs)
		}
	}
}
