// SPDX-License-Identifier: Apache-2.0

package dom_test

import (
	"slices"
	"testing"

	"browser/dom"
)

// A button that hands its click to the link around it still runs its own
// activation behavior first (popovertarget and commandfor belong there);
// a disabled one does not.
func TestButtonInLinkActivationOrder(t *testing.T) {
	for _, tc := range []struct {
		markup string
		want   []string
	}{
		{`<a href=x><button type=button popovertarget=p id=c>b</button></a>`, []string{"button", "a"}},
		{`<a href=x><button type=button commandfor=p command=show-popover id=c>b</button></a>`, []string{"button", "a"}},
		{`<a href=x><input type=button popovertarget=p id=c></a>`, []string{"input", "a"}},
		{`<a href=x><button disabled id=c>b</button></a>`, []string{"a"}},
		{`<form><a href=x><button popovertarget=p id=c>b</button></a></form>`, []string{"button"}},
	} {
		doc := parse(tc.markup)
		var got []string
		doc.ActivationHook = func(n *dom.Node, _ *dom.Event) { got = append(got, n.LocalName) }
		ev := dom.NewEvent("click", true, true)
		ev.Interface = "PointerEvent"
		dom.Dispatch(doc.GetElementByID("c"), ev, nil)
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: activated %v, want %v", tc.markup, got, tc.want)
		}
	}
}
