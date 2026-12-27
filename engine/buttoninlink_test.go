// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A click on a button with nothing to do of its own follows the link
// around it, as judged after the click listeners.
func TestButtonInsideLink(t *testing.T) {
	cases := []struct {
		name, markup, onclick, hash string
		// eval, if set, is the only way the case is run (else a user's
		// click and click())
		eval string
	}{
		{"button", `<a href=#nav><button id=c>b</button></a>`, "", "#nav", ""},
		{"span in button", `<a href=#nav><button><span id=c>b</span></button></a>`, "", "#nav", ""},
		{"type=button in form", `<form><a href=#nav><button type=button id=c>b</button></a></form>`, "", "#nav", ""},
		{"input button", `<a href=#nav><input type=button id=c></a>`, "", "#nav", ""},
		{"submit without form", `<a href=#nav><input type=submit id=c></a>`, "", "#nav", ""},
		{"reset without form", `<a href=#nav><button type=reset id=c>b</button></a>`, "", "#nav", ""},
		{"button in a shadow tree", `<a href=#nav><div id=c></div></a><script>document.getElementById("c").attachShadow({mode: "open"}).innerHTML = "<button>b</button>"</script>`, "", "#nav", ""},
		{"popovertarget", `<a href=#nav><button type=button popovertarget=x id=c>b</button></a>`, "", "#nav", ""},
		{"type with a space is submit", `<form><a href=#nav><button type=" button" id=c>b</button></a></form>`, "", "", ""},
		{"submit in form", `<form><a href=#nav><button id=c>b</button></a></form>`, "", "", ""},
		{"form in link", `<a href=#nav><form><button id=c>b</button></form></a>`, "", "", ""},
		{"reset in form", `<form><a href=#nav><input type=reset id=c></a></form>`, "", "", ""},
		{"image in form", `<form><a href=#nav><input type=image id=c></a></form>`, "", "", ""},
		{"checkbox", `<a href=#nav><input type=checkbox id=c></a>`, "", "", ""},
		{"prevented", `<a href=#nav><button id=c>b</button></a>`, "e.preventDefault()", "", ""},
		{"prevented on the link", `<a href=#nav onclick="event.preventDefault()"><button id=c>b</button></a>`, "", "", ""},
		{"becomes submit", `<form><a href=#nav><button type=button id=c>b</button></a></form>`, "c.type='submit'", "", ""},
		{"stops submitting", `<form><a href=#nav><button id=c>b</button></a></form>`, "c.type='button'", "#nav", ""},
		{"disabled by listener", `<form><a href=#nav><button id=c>b</button></a></form>`, "c.disabled=true", "", ""},
		{"reset disabled by listener", `<form><a href=#nav><button type=reset id=c>b</button></a></form>`, "c.disabled=true", "", ""},
		{"plain button disabled by listener", `<form><a href=#nav><button type=button id=c>b</button></a></form>`, "c.disabled=true", "#nav", ""},
		{"input submit disabled by listener", `<form><a href=#nav><input type=submit id=c></a></form>`, "c.disabled=true", "#nav", ""},
		{"input reset disabled by listener", `<form><a href=#nav><input type=reset id=c></a></form>`, "c.disabled=true", "#nav", ""},
		{"image disabled by listener", `<form><a href=#nav><input type=image id=c></a></form>`, "c.disabled=true", "#nav", ""},
		{"image without form", `<a href=#nav><input type=image id=c></a>`, "", "#nav", ""},
		{"disabled button", `<a href=#nav><button disabled id=c>b</button></a>`, "", "", ""},
		{"disabled submit in form", `<form><a href=#nav><button disabled id=c>b</button></a></form>`, "", "", `c.dispatchEvent(new MouseEvent("click", {bubbles: true}))`},
		{"disabled reset in form", `<form><a href=#nav><button type=reset disabled id=c>b</button></a></form>`, "", "", `c.dispatchEvent(new MouseEvent("click", {bubbles: true}))`},
		{"disabled plain button in form", `<form><a href=#nav><button type=button disabled id=c>b</button></a></form>`, "", "#nav", `c.dispatchEvent(new MouseEvent("click", {bubbles: true}))`},
		{"disabled input submit in form", `<form><a href=#nav><input type=submit disabled id=c></a></form>`, "", "#nav", `c.dispatchEvent(new MouseEvent("click", {bubbles: true}))`},
		{"disabled input image in form", `<form><a href=#nav><input type=image disabled id=c></a></form>`, "", "#nav", `c.dispatchEvent(new MouseEvent("click", {bubbles: true}))`},
		{"disabled submit without form", `<a href=#nav><input type=submit disabled id=c></a>`, "", "#nav", `c.dispatchEvent(new MouseEvent("click", {bubbles: true}))`},
		{"moved out", `<a href=#nav><button id=c>b</button></a>`, "document.body.append(c)", "#nav", ""},
		{"moved to another link", `<a href=#nav><button id=c>b</button></a><a href=#other id=o>o</a>`, "o.append(c)", "#nav", ""},
		{"removed", `<a href=#nav><button id=c>b</button></a>`, "c.remove()", "#nav", ""},
		{"label around", `<a href=#nav><label for=k><button type=button id=c>b</button></label></a>`, "", "", ""},
		{"slotted into a link", `<div id=h><button id=c>b</button></div><script>document.getElementById("h").attachShadow({mode: "open"}).innerHTML = "<a href=#nav><slot></slot></a>"</script>`, "", "#nav", ""},
		{"does not bubble", `<a href=#nav><button id=c>b</button></a>`, "", "", `c.dispatchEvent(new MouseEvent("click"))`},
		{"bubbles", `<a href=#nav><button id=c>b</button></a>`, "", "#nav", `c.dispatchEvent(new MouseEvent("click", {bubbles: true}))`},
		{"stays in an open shadow tree", `<a href=#nav><div id=h></div></a><script>window.sc = document.getElementById("h").attachShadow({mode: "open"}).appendChild(document.createElement("button"))</script>`, "", "", `sc.dispatchEvent(new MouseEvent("click", {bubbles: true}))`},
		{"stays in a closed shadow tree", `<a href=#nav><div id=h></div></a><script>window.sc = document.getElementById("h").attachShadow({mode: "closed"}).appendChild(document.createElement("button"))</script>`, "", "", `sc.dispatchEvent(new MouseEvent("click", {bubbles: true}))`},
		{"composed out of a shadow tree", `<a href=#nav><div id=h></div></a><script>window.sc = document.getElementById("h").attachShadow({mode: "closed"}).appendChild(document.createElement("button"))</script>`, "", "#nav", `sc.dispatchEvent(new MouseEvent("click", {bubbles: true, composed: true}))`},
		{"link loses href", `<a href=#nav id=l><button id=c>b</button></a>`, "l.removeAttribute('href')", "", ""},
		{"link gains href", `<a id=l><button id=c>b</button></a>`, "l.href='#nav'", "#nav", ""},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var i int
		fmt.Sscan(strings.TrimPrefix(r.URL.Path, "/"), &i)
		if i < 0 || i >= len(cases) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprintf(w, `<!doctype html><body>%s<script>
const c = window.sc || document.getElementById("c");
c.addEventListener("click", e => { %s });
document.addEventListener("submit", e => e.preventDefault());
</script>`, cases[i].markup, cases[i].onclick)
	}))
	defer srv.Close()

	tp := newTestPage(t, false, func(c *Config) { c.ScriptingEnabled = true })
	// a user's click and a script's click() behave alike
	for _, user := range []bool{true, false} {
		for i, tc := range cases {
			if tc.eval != "" && user {
				continue
			}
			u := fmt.Sprintf("%s/%d?user=%v", srv.URL, i, user)
			tp.load(u)
			if tc.eval != "" {
				tp.Eval(tc.eval)
			} else if user {
				tp.click("c")
			} else {
				tp.Eval(`document.getElementById("c").click()`)
			}
			tp.idle()
			if got := strings.TrimPrefix(tp.url(), u); got != tc.hash {
				t.Errorf("%s (user click %v): went to %q, want %q", tc.name, user, got, tc.hash)
			}
		}
	}
}
