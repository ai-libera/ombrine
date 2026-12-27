package ui

import (
	"testing"

	"browser/a11y"
	"browser/platform"
)

func TestPhoneAccessibility(t *testing.T) {
	h := startTouch(t, 800, 1600, 2, true, Config{})
	hub := h.b.Hub()
	hub.SetActive(true)
	h.call(func() {
		b := h.b
		b.a11ySync()
		root := hub.Root()
		tabs, ok := root.Node(axPhoneTabs)
		if !ok || tabs.Bounds != b.dev(b.phoneTabsRect()) || root.Has(axTabList) {
			t.Error("wrong toolbar")
		}
		click := func(id a11y.NodeID) {
			b.chromeAction(a11y.Action{Kind: a11y.DoDefault, Node: id})
			b.a11ySync()
		}
		click(axPhoneTabs)
		id := b.acc.ax.tabIDs[b.cur()]
		if !root.Has(axTabList) || !root.Has(id) || root.Has(axWebView) || root.Has(axAddr) {
			t.Error("switcher should replace the page")
		}
		click(id)
		if !root.Has(axWebView) || root.Has(id) {
			t.Error("card did not restore page")
		}
		click(axMenuBtn)
		if !root.Has(axMenu) || root.Has(axWebView) {
			t.Error("menu should replace the page")
		}
	})
}

func TestPhoneAccessibilityKeyboard(t *testing.T) {
	h, w := startIME(t)
	h.b.Hub().SetActive(true)
	h.call(func() {
		b := h.b
		b.a11ySync()
		click := func(id a11y.NodeID) {
			b.chromeAction(a11y.Action{Kind: a11y.DoDefault, Node: id})
			b.a11ySync()
		}
		b.focusAddress()
		w.states = nil
		click(axAddr)
		if w.last().Kind != platform.TextInputURL {
			t.Error("reactivating the address bar did not resend the URL editor")
		}
		click(axPhoneTabs)
		w.states = nil
		count := len(b.tabs)
		click(axNewTab)
		if len(b.tabs) != count+1 || w.last().Kind != platform.TextInputURL {
			t.Error("New Tab did not focus the URL editor")
		}
	})
}
