package engine

import (
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"testing"

	"browser/dom"
)

func editRuleForm(cmd string) func(*dom.Node) bool {
	return allOf(formWith("op", "rulecss"), formWith("cmd", cmd))
}

func openRuleEditor(t *testing.T, target *testPage) *testPage {
	t.Helper()
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=element&el="+childRef(t, target, "add"))
	waitText(t, tp, "edit rule", "Edit rule")
	ipAct(tp, editRuleForm("edit"), nil, "cmd=edit")
	waitText(t, tp, "editor", "Apply rule")
	return tp
}

func TestInspectEditRule(t *testing.T) {
	t.Parallel()
	const prefix = `/* café */ #add{width:24px} .also, #add /* comment */{`
	const body = ` /* } */ width:80px; height:23px; --message:'</textarea><img>'; `
	const suffix = `} #peer{height:12px}
@media (max-width: 840px), (max-height: 580px) {
  main { padding: 18px 4% 24px }
  h1 { font-size: 38px }
}
@media (max-width: 640px) { button { padding: 10px 12px } }`
	const edited = ` width:125px !important; height:23px; --message:'a;}'; `
	server := newServer(t, map[string]string{
		"/": `<!doctype html><meta charset=utf-8><style id=sheet>` + prefix + body + suffix + `</style><div id=add></div><div class=also></div><div id=peer></div>`,
	})
	target := newWebPage(t)
	target.load(server.URL + "/")
	target.settle()
	tp := openRuleEditor(t, target)
	if hasElement(tp, func(n *dom.Node) bool { return n.IsHTMLElement("img") }) {
		t.Fatal("rule source escaped textarea")
	}
	tp.do(func(d *Doc) {
		field := d.Document().GetElementByID("rule-body")
		if field == nil || field.Value() != body {
			t.Errorf("missing or changed source: %q", d.Document().Body().TextContent())
			return
		}
		if d.Document().Focused() != field {
			t.Error("opening a rule did not focus its editor")
		}
		// Editing the text alone, or submitting without user activation,
		// may never change the target.
		field.SetValue("width:500px")
		d.ds.consumeActivation()
		form := field.FormOwner()
		for _, btn := range form.FormElements() {
			if btn.GetAttr("value") == "apply" {
				d.ds.ipageSubmit(form, btn)
			}
		}
	})
	tp.idle()
	check := func(want string, width int) {
		t.Helper()
		target.do(func(d *Doc) {
			n := d.Document().GetElementByID("add")
			vals, box := d.AgentStyle(n, []string{"width"})
			if got := d.Document().GetElementByID("sheet").TextContent(); got != prefix+want+suffix || n.HasAttribute("style") {
				t.Errorf("unexpected sheet %q or inline style %q", got, n.GetAttr("style"))
			}
			if int(box.Border.W()) != width {
				t.Errorf("got box width %v (%s), want %d", box.Border.W(), vals["width"], width)
			}
		})
	}
	check(body, 80)
	const invalid = "width:5px} #peer{height:111px"
	ipAct(tp, editRuleForm("apply"), map[string]string{"body": invalid}, "cmd=apply")
	waitText(t, tp, "invalid edit", "Enter CSS declarations")
	tp.do(func(d *Doc) {
		field := d.Document().GetElementByID("rule-body")
		if field == nil || field.Value() != invalid {
			t.Error("discarded input after a rejected edit")
		}
	})
	check(body, 80)
	ipAct(tp, editRuleForm("apply"), map[string]string{"body": edited}, "cmd=apply")
	waitText(t, tp, "undo", "Undo rule edit")
	check(edited, 125)
	wantJS(t, target, `getComputedStyle(document.querySelector(".also")).width`, `"125px"`)
	wantJS(t, target, `document.getElementById("sheet").sheet.cssRules[1].style.width`, `"125px"`)
	if strings.Contains(tp.url(), "body=") || strings.Contains(tp.url(), "125px") || strings.Contains(tp.url(), "rulecss") {
		t.Errorf("rule leaked into URL: %s", tp.url())
	}
	ipAct(tp, editRuleForm("undo"), nil, "cmd=undo")
	target.waitFor("undo", func(d *Doc) bool {
		return d.Document().GetElementByID("sheet").TextContent() == prefix+body+suffix
	})
	check(body, 80)
	wantJS(t, target, `getComputedStyle(document.querySelector(".also")).width`, `"80px"`)
}

func TestInspectEditRuleStale(t *testing.T) {
	t.Parallel()
	for _, undo := range []bool{false, true} {
		const initial = "#add{width:29px} #peer{height:19px}"
		target := loadPage(t, `<style id=sheet>`+initial+`</style><div id=add></div><div id=peer></div>`)
		tp := openRuleEditor(t, target)
		cmd, want := "apply", initial
		if undo {
			ipAct(tp, editRuleForm("apply"), map[string]string{"body": "width:60px"}, "cmd=apply")
			waitText(t, tp, "undo", "Undo rule edit")
			cmd, want = "undo", "#add{width:60px} #peer{height:19px}"
		}
		// The stylesheet text is unchanged by this sibling CSSOM edit.
		wantJS(t, target, `(document.getElementById("sheet").sheet.cssRules[1].style.height="51px")`, `"51px"`)
		ipAct(tp, editRuleForm(cmd), map[string]string{"body": "width:99px"}, "cmd="+cmd)
		waitText(t, tp, "stale edit refused", "The stylesheet changed")
		wantJS(t, target, `getComputedStyle(document.getElementById("peer")).height`, `"51px"`)
		target.do(func(d *Doc) {
			if got := d.Document().GetElementByID("sheet").TextContent(); got != want {
				t.Errorf("stale %s changed %q to %q", cmd, want, got)
			}
			for _, r := range inspectElement(d, d.Document().GetElementByID("add"), false).Rules.Matched {
				if r.Edit != nil {
					t.Error("rule offered in a changed CSSOM sheet")
				}
			}
		})
	}
}

func TestInspectEditRulePolicy(t *testing.T) {
	t.Parallel()
	const code = "#add{width:53px}"
	hash := sha256.Sum256([]byte(code))
	s := newCSPServer(t, map[string]cspPage{
		"/": {hdr: cspHdr("style-src 'nonce-n' 'sha256-" + base64.StdEncoding.EncodeToString(hash[:]) + "'"),
			body: `<!doctype html><style id=sheet>` + code + `</style><style nonce=n id=allowed>#other{width:12px}</style>
<style>#add{width:61px}</style><div id=add></div><div id=other></div>`},
	})
	target := newWebPage(t)
	target.load(s.URL + "/")
	target.settle()
	tp := openRuleEditor(t, target)
	ipAct(tp, editRuleForm("apply"), map[string]string{"body": "width:80px"}, "cmd=apply")
	waitText(t, tp, "CSP denial", "content security policy blocks")
	target.do(func(d *Doc) {
		if got := d.Document().GetElementByID("sheet").TextContent(); got != code {
			t.Errorf("changed hash-only style: %q", got)
		}
		n := d.Document().GetElementByID("other")
		edit := inspectElement(d, n, false).Rules.Matched[0].Edit
		if edit == nil {
			t.Error("nonce-authorized rule missing")
			return
		}
		next, msg := edit.apply(d, "width:88px", false)
		if next == nil || d.Document().GetElementByID("allowed").TextContent() != "#other{width:88px}" {
			t.Errorf("nonce-authorized edit failed: %s", msg)
		}
	})
}

func TestInspectEditRulePause(t *testing.T) {
	t.Parallel()
	for _, cmd := range []string{"apply", "undo"} {
		target := loadPage(t, `<style id=sheet>#add{width:53px}</style><div id=add></div>`)
		tp := openRuleEditor(t, target)
		want := "#add{width:53px}"
		if cmd == "undo" {
			ipAct(tp, editRuleForm("apply"), map[string]string{"body": "width:78px"}, "cmd=apply")
			waitText(t, tp, "undo", "Undo rule edit")
			want = "#add{width:78px}"
		}
		// A breakpoint fires after submission but before the task runs.
		// Resuming it must not allow the old command through.
		resume := holdInspectTarget(t, target)
		ipAct(tp, editRuleForm(cmd), map[string]string{"body": "width:99px"}, "cmd="+cmd)
		target.inspectEpoch.Add(1)
		resume()
		waitText(t, tp, "edit across pause refused", "The stylesheet changed")
		target.do(func(d *Doc) {
			if got := d.Document().GetElementByID("sheet").TextContent(); got != want {
				t.Errorf("queued %s changed %q to %q", cmd, want, got)
			}
		})
	}
}

func TestInspectEditRuleBoundaries(t *testing.T) {
	t.Parallel()
	const code = "#add{width:53px}"
	target := loadPage(t, `<style id=sheet>`+code+`</style><div id=add></div>`)
	target.do(func(d *Doc) {
		n, owner := d.Document().GetElementByID("add"), d.Document().GetElementByID("sheet")
		orig := inspectElement(d, n, false).Rules.Matched[0].Edit
		if orig == nil {
			t.Error("no edit")
			return
		}
		for _, body := range []string{"width:0} #other {color:red", "width:0} /*", "width:0; & {height:0}", "width:10px; /*", "width:0;\u202e", strings.Repeat("x", inspectInlineMax)} {
			if after, _ := orig.apply(d, body, false); after != nil || owner.TextContent() != code {
				t.Errorf("accepted %.44q", body)
			}
		}
		owner.SetAttribute("media", "all")
		if after, _ := orig.apply(d, "width:11px", false); after != nil || owner.TextContent() != code {
			t.Error("overwrote a sheet after its media changed")
		}
		owner.RemoveAttribute("media")
		empty, msg := orig.apply(d, "", false)
		if empty == nil || owner.TextContent() != "#add{}" {
			t.Errorf("clear failed: %s", msg)
			return
		}
		restored, msg := empty.apply(d, orig.Body(), true)
		if restored == nil || owner.TextContent() != code {
			t.Errorf("undo failed: %s", msg)
			return
		}
		// The same owner and identical source now belong to a different
		// sheet, so an action from the original capture must not replay.
		if after, _ := orig.apply(d, "width:11px", false); after != nil || owner.TextContent() != code {
			t.Error("replayed a stale action")
		}
		d.Document().URL += "/other/"
		if after, _ := restored.apply(d, "width:11px", false); after != nil || owner.TextContent() != code {
			t.Error("rebased the sheet against a different URL")
		}
	})
}

func TestInspectEditRuleExternal(t *testing.T) {
	t.Parallel()
	s := newServer(t, map[string]string{
		"/":          `<!doctype html><link rel=stylesheet href="/sheet.css"><style>@media all {#add{height:20px}}</style><div id=add></div>`,
		"/sheet.css": "#add{width:78px}",
	})
	target := newWebPage(t)
	target.load(s.URL + "/")
	target.settle()
	target.do(func(d *Doc) {
		rules := inspectElement(d, d.Document().GetElementByID("add"), false).Rules.Matched
		if len(rules) < 2 {
			t.Errorf("missing rules: %+v", rules)
		}
		for _, r := range rules {
			if r.Edit != nil {
				t.Errorf("editable external or nested rule: %+v", r)
			}
		}
	})
}
