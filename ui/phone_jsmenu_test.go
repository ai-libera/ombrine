package ui

import (
	"math"
	"strings"
	"testing"

	"browser/a11y"
	"browser/internal/geom"
	"browser/internal/i18n"
	"browser/platform"
	"browser/profile"
)

// Tests of the phone toolbar redesign:
//   - JS button removed from the phone toolbar, address bar widened while
//     keeping >= 48 dp / 44 pt touch targets for tabs and menu;
//   - JavaScript entry in the ⋮ menu showing current state and opening
//     the full tier + Remember sheet;
//   - compact in-bar JS indicator shown only when the site's JS tier
//     differs from the global default, with hit-testing and tap-to-open;
//   - keyboard navigation and accessibility tree coverage.

func TestPhoneToolbarWidenedNoJSButton(t *testing.T) {
	cases := []struct {
		name     string
		w, h     float64
		scale    float64
		minAddrW float64
	}{
		{"iphone-390x844", 390, 844, 3.0, 280},
		{"android-412x915", 412, 915, 2.625, 302},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pw := int(math.Round(tc.w * tc.scale))
			ph := int(math.Round(tc.h * tc.scale))
			h := startTouch(t, pw, ph, tc.scale, true, Config{})
			h.call(func() {
				b := h.b
				if !b.phoneLayout() {
					t.Error("expected phone layout")
					return
				}
				if r := b.jsButtonRect("js"); !r.Empty() {
					t.Errorf("toolbar still has JS button %v", r)
				}
				if r := b.jsButtonRect("jspin"); !r.Empty() {
					t.Errorf("toolbar still has JS pin %v", r)
				}
				ar := b.addressRect()
				tabs := b.phoneTabsRect()
				menu := b.menuButtonRect()
				// Touch target minimums: >= 48 dp (Android) and >= 44 pt (iOS)
				for name, r := range map[string]geom.Rect{"tabs": tabs, "menu": menu} {
					if r.W() < 48-0.01 || r.H() < 48-0.01 {
						t.Errorf("%s touch target %v smaller than 48x48", name, r)
					}
					if r.Min.Y < 0 || r.Max.Y > phToolH || r.Max.X > b.uiW()+0.01 {
						t.Errorf("%s %v outside toolbar (width %v)", name, r, b.uiW())
					}
				}
				if ar.H() < 48-0.01 || ar.W() < tc.minAddrW {
					t.Errorf("address bar %v narrower than %v", ar, tc.minAddrW)
				}
				if ar.Max.X > tabs.Min.X+0.01 || tabs.Max.X > menu.Min.X+0.01 {
					t.Errorf("overlap: addr %v tabs %v menu %v", ar, tabs, menu)
				}
			})
		})
	}
}

func TestPhoneMenuJavaScriptEntry(t *testing.T) {
	srv := jsTierServer(t)
	prof := profile.OpenInMemory()
	h := startTouch(t, 1082, 2402, 2.625, true, Config{Profile: prof, Home: srv.URL + "/"})
	waitUntil(t, "scripts ran by default", func() bool {
		_, title := h.shown()
		return strings.Contains(title, "RAN")
	})

	// Open ⋮ menu: JavaScript row shows current state ("Allowed") and opens popupJS
	var jsRow geom.Rect
	found := false
	h.call(func() {
		b := h.b
		b.openPopup(popupMenu, false)
		items := b.popupItems()
		_, rows := b.popupRect(items)
		for i, it := range items {
			if it.id == "js" {
				found = true
				if it.disabled || !it.sub || it.label != "JavaScript" || it.hint != "Allowed" {
					t.Errorf("menu js item = %+v, want enabled sub-item JavaScript / Allowed", it)
				}
				jsRow = rows[i]
			}
		}
	})
	if !found {
		t.Fatal("phone ⋮ menu has no js entry")
	}

	// Tap the JavaScript row -> opens the JS tier + Remember bottom sheet
	h.tapUI(geom.Pt(jsRow.Min.X+jsRow.W()/2, jsRow.Min.Y+jsRow.H()/2))
	var blockRow geom.Rect
	var popKind popupKind
	h.call(func() {
		b := h.b
		popKind = b.pop.kind
		if b.pop.kind != popupJS {
			return
		}
		items := b.popupItems()
		_, rows := b.popupRect(items)
		var ids []string
		for i, it := range items {
			ids = append(ids, it.id)
			if it.id == "js-block" {
				blockRow = rows[i]
			}
		}
		if got := strings.Join(ids, ","); got != ",js-block,js-firstParty,js-allow,,js-remember" {
			t.Errorf("popupJS rows = %q", got)
		}
	})
	if popKind != popupJS {
		t.Fatalf("tapping menu js row opened %v, want popupJS", popKind)
	}

	// Choose Blocked -> page reloads with 3 scripts blocked
	h.tapUI(geom.Pt(blockRow.Min.X+blockRow.W()/2, blockRow.Min.Y+blockRow.H()/2))
	waitUntil(t, "blocked reload", func() bool {
		var ok bool
		h.call(func() {
			v := h.b.jsViewOf(h.b.cur())
			ok = v.tier == profile.JSBlocked && v.scripts == 3
		})
		return ok
	})

	// Menu now reflects "Blocked (3)" and the Remember option works from the sheet
	h.call(func() {
		b := h.b
		b.openPopup(popupMenu, false)
		items := b.popupItems()
		_, rows := b.popupRect(items)
		for i, it := range items {
			if it.id == "js" {
				if it.hint != "Blocked (3)" {
					t.Errorf("menu js hint = %q, want %q", it.hint, "Blocked (3)")
				}
				jsRow = rows[i]
			}
		}
	})
	h.tapUI(geom.Pt(jsRow.Min.X+jsRow.W()/2, jsRow.Min.Y+jsRow.H()/2))
	var remRow geom.Rect
	h.call(func() {
		items := h.b.popupItems()
		_, rows := h.b.popupRect(items)
		for i, it := range items {
			if it.id == "js-remember" {
				remRow = rows[i]
			}
		}
	})
	h.tapUI(geom.Pt(remRow.Min.X+remRow.W()/2, remRow.Min.Y+remRow.H()/2))
	waitUntil(t, "site block remembered", func() bool {
		ss, ok := prof.Prefs().Site("127.0.0.1")
		return ok && ss.JavaScript == profile.ToggleBlock
	})
	h.call(func() { h.b.closePopup() })

	// Internal page: JavaScript row is disabled
	h.call(func() {
		b := h.b
		tb := b.cur()
		tb.url = "about:welcome"
		b.openPopup(popupMenu, false)
		for _, it := range b.popupItems() {
			if it.id == "js" && !it.disabled {
				t.Errorf("internal page js menu item should be disabled: %+v", it)
			}
		}
		b.closePopup()
	})
}

// Use a committed page so a late initial navigation cannot overwrite
// the site whose JavaScript settings the test is exercising.
func startPhoneJSSite(t *testing.T, w, h int, scale float64, prof *profile.Profile) *bh {
	t.Helper()
	srv := jsTierServer(t)
	win := startTouch(t, w, h, scale, true, Config{Profile: prof, Home: srv.URL + "/"})
	waitUntil(t, "site scripts ran", func() bool {
		_, title := win.shown()
		return strings.Contains(title, "RAN")
	})
	return win
}

func TestPhoneJSAddressBarIndicatorRule(t *testing.T) {
	prof := profile.OpenInMemory()
	h := startPhoneJSSite(t, 1170, 2532, 3.0, prof)
	const siteKey = "127.0.0.1"

	indPt := func() (pt geom.Point, ar geom.Rect, textX float64) {
		h.call(func() {
			ar = h.b.addressRect()
			textX = h.b.addrTextX()
			// Where the indicator sits when shown: right of the padlock
			pt = geom.Pt(h.b.siteIconRect().Max.X+14, ar.Min.Y+ar.H()/2)
		})
		return
	}

	// 1. Default state (global Allowed, site Allowed): NO indicator shown
	pt, ar, textX := indPt()
	if textX != ar.Min.X+32 {
		t.Fatalf("default state: addrTextX = %v, want %v (no extra indicator)", textX, ar.Min.X+32)
	}
	h.call(func() {
		if got := h.b.buttonAt(pt.X, pt.Y); got != "" {
			t.Errorf("default state: buttonAt(indicator slot) = %q, want empty", got)
		}
		if !h.b.inAddressBar(int(pt.X*h.b.scale), int(pt.Y*h.b.scale)) {
			t.Error("default state: point right of padlock should be inAddressBar")
		}
	})

	// 2. Non-default (site Blocked under global Allowed): indicator shown & tappable
	h.call(func() { h.b.cur().js.set(siteKey, profile.JSBlocked) })
	pt, ar, textX = indPt()
	if textX <= ar.Min.X+40 {
		t.Fatalf("blocked under allow-default: addrTextX = %v, want shifted right for indicator", textX)
	}
	h.call(func() {
		if got := h.b.buttonAt(pt.X, pt.Y); got != "js" {
			t.Errorf("blocked state: buttonAt(indicator) = %q, want \"js\"", got)
		}
		if h.b.inAddressBar(int(pt.X*h.b.scale), int(pt.Y*h.b.scale)) {
			t.Error("blocked state: indicator hit area must not be treated as address bar text")
		}
	})
	// Tapping the indicator opens popupJS and does NOT focus the address bar
	h.tapUI(pt)
	h.call(func() {
		if h.b.pop.kind != popupJS {
			t.Errorf("tapping indicator opened %v, want popupJS", h.b.pop.kind)
		}
		if h.b.addrFocus {
			t.Error("tapping indicator focused the address bar")
		}
		h.b.closePopup()
	})

	// While editing the address bar, the indicator hides to leave full width
	h.call(func() {
		h.b.focusAddress()
		if got := h.b.addrTextX(); got != h.b.addressRect().Min.X+32 {
			t.Errorf("while addrFocus: addrTextX = %v, want %v", got, h.b.addressRect().Min.X+32)
		}
		h.b.blurAddress()
	})

	// 3. First-party only under global Allowed: indicator shown
	h.call(func() { h.b.cur().js.set(siteKey, profile.JSFirstParty) })
	_, ar, textX = indPt()
	if textX <= ar.Min.X+40 {
		t.Errorf("first-party under allow-default: indicator not shown (addrTextX=%v)", textX)
	}

	// 4. Global Blocked (block-by-default):
	prof.Prefs().Update(func(p *profile.Prefs) { p.JavaScript, p.JavaScriptFirstParty = false, false })
	h.call(func() { h.b.cur().js.del(siteKey) })
	// Site in default (Blocked) state: nothing extra shown
	_, ar, textX = indPt()
	if textX != ar.Min.X+32 {
		t.Errorf("blocked under block-default: indicator should be hidden (addrTextX=%v, want %v)", textX, ar.Min.X+32)
	}
	// Site Allowed under block-by-default: indicator IS shown
	h.call(func() { h.b.cur().js.set(siteKey, profile.JSAllowed) })
	pt, ar, textX = indPt()
	if textX <= ar.Min.X+40 {
		t.Errorf("allowed under block-default: indicator not shown (addrTextX=%v)", textX)
	}
	h.tapUI(pt)
	h.call(func() {
		if h.b.pop.kind != popupJS {
			t.Errorf("tapping allow-under-block-default indicator opened %v, want popupJS", h.b.pop.kind)
		}
		h.b.closePopup()
	})

	// 5. Global First-party only: default hidden, Allowed/Blocked shown
	prof.Prefs().Update(func(p *profile.Prefs) { p.JavaScript, p.JavaScriptFirstParty = false, true })
	h.call(func() { h.b.cur().js.del(siteKey) })
	_, ar, textX = indPt()
	if textX != ar.Min.X+32 {
		t.Errorf("first-party under first-party default: indicator should be hidden (addrTextX=%v)", textX)
	}
	h.call(func() { h.b.cur().js.set(siteKey, profile.JSBlocked) })
	_, ar, textX = indPt()
	if textX <= ar.Min.X+40 {
		t.Errorf("blocked under first-party default: indicator not shown (addrTextX=%v)", textX)
	}

	// 6. Internal page: never shows indicator even under non-allow default
	h.call(func() {
		h.b.cur().url = "about:welcome"
		ar, textX = h.b.addressRect(), h.b.addrTextX()
	})
	if textX != ar.Min.X+32 {
		t.Errorf("internal page: indicator should be hidden (addrTextX=%v)", textX)
	}
}

func TestPhoneJSKeyboardAndAccessibility(t *testing.T) {
	h := startPhoneJSSite(t, 1082, 2402, 2.625, profile.OpenInMemory())
	const siteKey = "127.0.0.1"

	// Activate accessibility hub
	hub := h.b.Hub()
	root := hub.Root()
	unsub := hub.Subscribe(func(a11y.TreeID, []a11y.Event) {})
	defer unsub()
	hub.SetActive(true)
	defer hub.SetActive(false)

	// Default state: toolbar accessibility tree has menu & addr, no axJS
	h.call(func() { h.b.dirtyCh = true; h.b.a11ySync() })
	waitTree(t, root, "phone toolbar default", func(v a11y.View) bool {
		return v.Node(axMenuBtn) != nil && v.Node(axAddr) != nil
	})
	root.Read(func(v a11y.View) {
		if n := v.Node(axJS); n != nil {
			t.Errorf("default phone toolbar should not expose axJS: %+v", n)
		}
	})
	h.call(func() {
		if containsStr(h.b.toolbarItems(), "js") {
			t.Errorf("default phone toolbarItems should not include js: %v", h.b.toolbarItems())
		}
	})

	// Keyboard: open ⋮ menu with Alt+F, arrow to JavaScript, press Enter -> popupJS
	h.win.Inject(platform.KeyEvent{Key: "f", Code: "KeyF", Mods: platform.ModAlt, Down: true})
	h.win.Inject(platform.KeyEvent{Key: "f", Code: "KeyF", Mods: platform.ModAlt})
	var jsIdx int
	var popKind popupKind
	h.call(func() {
		popKind = h.b.pop.kind
		jsIdx = -1
		if h.b.pop.kind != popupMenu {
			return
		}
		for i, it := range h.b.popupItems() {
			if it.id == "js" {
				jsIdx = i
			}
		}
	})
	if popKind != popupMenu {
		t.Fatalf("Alt+F did not open menu: %v", popKind)
	}
	if jsIdx < 0 {
		t.Fatal("menu has no js row")
	}
	// Check menu item accessibility node
	h.call(func() { h.b.a11ySync() })
	waitTree(t, root, "phone menu js item", func(v a11y.View) bool {
		n := v.Node(axMenuRow + a11y.NodeID(jsIdx))
		return n != nil && n.Name == "JavaScript" && n.Role == a11y.RoleMenuItem &&
			n.HasPopup == "menu" && n.States.Has(a11y.StateHasPopup) &&
			n.Description == "Allowed" && n.KeyShortcuts == ""
	})
	// Move keyboard focus to the JavaScript row and press Enter
	for i := 0; i < 30; i++ {
		var at bool
		h.call(func() { at = h.b.pop.focus == jsIdx })
		if at {
			break
		}
		h.key("ArrowDown", "", 0)
	}
	var gotFocus int
	h.call(func() { gotFocus = h.b.pop.focus })
	if gotFocus != jsIdx {
		t.Fatalf("could not reach js menu item by keyboard: focus=%d want %d", gotFocus, jsIdx)
	}
	h.key("Enter", "", 0)
	h.call(func() {
		popKind = h.b.pop.kind
		if h.b.pop.kind != popupJS {
			return
		}
		items := h.b.popupItems()
		if h.b.pop.focus < 0 || h.b.pop.focus >= len(items) || items[h.b.pop.focus].id != "js-allow" {
			t.Errorf("popupJS keyboard focus = %d, want js-allow", h.b.pop.focus)
		}
		h.b.closePopup()
	})
	if popKind != popupJS {
		t.Fatalf("Enter on menu js item opened %v, want popupJS", popKind)
	}

	// Non-default state: axJS appears in toolbar a11y tree and toolbarItems, and DoDefault opens popupJS
	h.call(func() {
		h.b.cur().js.set(siteKey, profile.JSBlocked)
		h.b.dirtyCh = true
		h.b.a11ySync()
		if !containsStr(h.b.toolbarItems(), "js") {
			t.Errorf("non-default phone toolbarItems should include js: %v", h.b.toolbarItems())
		}
	})
	waitTree(t, root, "phone in-bar axJS", func(v a11y.View) bool {
		n := v.Node(axJS)
		return n != nil && n.Role == a11y.RoleButton && n.HasPopup == "menu" &&
			strings.Contains(n.Name, "blocked") && !n.Bounds.Empty()
	})
	root.Do(a11y.Action{Kind: a11y.DoDefault, Node: axJS})
	waitUntil(t, "a11y DoDefault opened popupJS", func() bool {
		var ok bool
		h.call(func() { ok = h.b.pop.kind == popupJS })
		return ok
	})
	h.call(func() { h.b.closePopup() })
}

// TestPhoneMenuI18nJSFits checks that the phone ⋮ menu with a usable web
// page and the longest JavaScript tier label + blocked count fits in every
// UI language without clipping.
func TestPhoneMenuI18nJSFits(t *testing.T) {
	old := i18n.Current()
	t.Cleanup(func() { i18n.SetLanguage(old) })
	srv := jsTierServer(t)
	prof := profile.OpenInMemory()
	h := startTouch(t, 1170, 2532, 3.0, true, Config{Profile: prof, Home: srv.URL + "/"})
	waitUntil(t, "loaded", func() bool { _, ti := h.shown(); return strings.Contains(ti, "RAN") })
	h.call(func() {
		h.b.cur().js.set("127.0.0.1", profile.JSFirstParty)
		h.b.userAction(h.b.cur()).Reload()
	})
	waitUntil(t, "first-party", func() bool {
		var ok bool
		h.call(func() { ok = h.b.jsViewOf(h.b.cur()).scripts == 1 })
		return ok
	})
	for _, l := range i18n.Languages {
		i18n.SetLanguage(l)
		var over []string
		h.call(func() {
			h.b.openPopup(popupMenu, false)
			over = popupOverflow(h.b)
			h.b.closePopup()
		})
		for _, o := range over {
			t.Errorf("phone menu (%s) clipped: %s", l, o)
		}
	}
	i18n.SetLanguage(i18n.English)
}

func TestIsStripItemExactNames(t *testing.T) {
	wantTrue := []string{"tab0", "tab1", "tab42", "tabgroup0", "tabgroup12", "newtab", "tabsearch"}
	for _, name := range wantTrue {
		if !isStripItem(name) {
			t.Errorf("isStripItem(%q) = false, want true", name)
		}
	}
	wantFalse := []string{"", "tabs", "tabstrip", "tab", "tab-1", "tabgroup", "tabgroup-1", "tabfoo", "siteinfo", "js", "addr", "menu", "back"}
	for _, name := range wantFalse {
		if isStripItem(name) {
			t.Errorf("isStripItem(%q) = true, want false", name)
		}
	}
	if !tbIsIcon("tabs") {
		t.Error("tbIsIcon(\"tabs\") = false, want true")
	}
}

func TestPhoneToolbarFocusNavigation(t *testing.T) {
	h := startPhoneJSSite(t, 1082, 2402, 2.625, profile.OpenInMemory())
	const siteKey = "127.0.0.1"
	h.call(func() { h.b.setChromeFocus("") })

	focused := func() string {
		var f string
		h.call(func() { f = h.b.focusedItem() })
		return f
	}
	checkStep := func(desc, key string, mods platform.Mods, want string) {
		t.Helper()
		h.key(key, "", mods)
		if got := focused(); got != want {
			t.Fatalf("%s (%s): focusedItem = %q, want %q", desc, key, got, want)
		}
	}

	// Phone layout has no tab strip; tabStops = [siteinfo addr tabs menu]
	h.call(func() {
		if items := h.b.tabStripItems(); len(items) != 0 {
			t.Errorf("phone tabStripItems = %v, want empty", items)
		}
		if got := strings.Join(h.b.tabStops(), ","); got != "siteinfo,addr,tabs,menu" {
			t.Fatalf("default phone tabStops = %q, want siteinfo,addr,tabs,menu", got)
		}
	})

	// 1. Default state: forward Tab traverses all toolbar stops and enters page (no trap on "tabs")
	h.call(func() { h.b.setChromeFocus("siteinfo") })
	for _, want := range []string{"addr", "tabs", "menu", ""} {
		checkStep("phone default forward Tab", "Tab", 0, want)
	}

	// 2. Default state: backward Shift+Tab traverses in exact reverse order
	h.call(func() { h.b.setChromeFocus("menu") })
	for _, want := range []string{"tabs", "addr", "siteinfo", ""} {
		checkStep("phone default Shift+Tab", "Tab", platform.ModShift, want)
	}

	// 3. Default state: roving ArrowRight, ArrowLeft, Home, End across [siteinfo tabs menu]
	h.call(func() { h.b.setChromeFocus("siteinfo") })
	for _, want := range []string{"tabs", "menu", "siteinfo"} {
		checkStep("phone default ArrowRight", "ArrowRight", 0, want)
	}
	for _, want := range []string{"menu", "tabs", "siteinfo"} {
		checkStep("phone default ArrowLeft", "ArrowLeft", 0, want)
	}
	checkStep("phone default End from siteinfo", "End", 0, "menu")
	checkStep("phone default Home from menu", "Home", 0, "siteinfo")
	h.call(func() { h.b.setChromeFocus("tabs") })
	checkStep("phone default End from tabs", "End", 0, "menu")
	h.call(func() { h.b.setChromeFocus("tabs") })
	checkStep("phone default Home from tabs", "Home", 0, "siteinfo")

	// 4. Focus ring for "tabs" uses circular icon ring (not rounded-rect rad=7)
	h.call(func() {
		h.b.setChromeFocus("tabs")
		h.b.dirtyCh = true
		h.b.render()
		r := h.b.phoneTabsRect()
		img := h.win.Image()
		// A rad=7 rounded rect inset by 1px hits pixel (r.Min.X+3, r.Min.Y+3);
		// a circular ring (r inset 2px, rad=r.H()/2) does not touch that corner,
		// while it does paint colFocus at top-center (cx, r.Min.Y+2).
		s := h.b.scale
		corner := img.RGBAAt(int((r.Min.X+3)*s), int((r.Min.Y+3)*s))
		topMid := img.RGBAAt(int((r.Min.X+r.W()/2)*s), int((r.Min.Y+2)*s))
		fc := h.b.chromeTheme().Focus
		nearFocus := func(c [4]uint8) bool {
			dr := int(c[0]) - int(fc.R)
			dg := int(c[1]) - int(fc.G)
			db := int(c[2]) - int(fc.B)
			return dr*dr+dg*dg+db*db < 900
		}
		if nearFocus([4]uint8{corner.R, corner.G, corner.B, corner.A}) {
			t.Errorf("tabs focus ring painted corner pixel %v near colFocus %v (looks rectangular, want circular)", corner, fc)
		}
		if !nearFocus([4]uint8{topMid.R, topMid.G, topMid.B, topMid.A}) {
			t.Errorf("tabs focus ring missing at top-center %v (colFocus %v)", topMid, fc)
		}
	})

	// 5. Enter on "tabs" opens tab switcher; Escape closes it
	h.key("Enter", "", 0)
	h.call(func() {
		if !h.b.ph.sw.open {
			t.Error("Enter on tabs did not open tab switcher")
		}
	})
	h.key("Escape", "", 0)
	h.call(func() {
		if h.b.ph.sw.open {
			t.Error("Escape did not close tab switcher")
		}
	})

	// 6. Non-default JS state: "js" indicator appears in toolbar navigation & tooltip anchors to it
	h.call(func() {
		h.b.cur().js.set(siteKey, profile.JSBlocked)
		h.b.setChromeFocus("siteinfo")
		if got := strings.Join(h.b.tabStops(), ","); got != "siteinfo,js,addr,tabs,menu" {
			t.Fatalf("non-default phone tabStops = %q, want siteinfo,js,addr,tabs,menu", got)
		}
		// No dead gap between padlock and JS indicator
		if gap := h.b.phoneJSIndRect().Min.X - h.b.siteIconRect().Max.X; gap > 0.5 {
			t.Errorf("gap between siteIconRect and phoneJSIndRect = %.1f dp, want 0", gap)
		}
		// Hover tooltip anchors under phoneJSIndRect, not empty rect at x=0
		h.b.hoverBtn = "js"
		h.b.paintJSOverlay(h.win.Image().Bounds())
		wantX := "|" + itoa(int(h.b.phoneJSIndRect().Min.X)) + "|"
		if !strings.Contains(h.b.jsui.shownKey, wantX) {
			t.Errorf("phone js hover tooltip key = %q, want anchor %q", h.b.jsui.shownKey, wantX)
		}
		h.b.hoverBtn = ""
		h.b.paintJSOverlay(h.win.Image().Bounds())
	})
	for _, want := range []string{"js", "addr", "tabs", "menu", ""} {
		checkStep("phone non-default forward Tab", "Tab", 0, want)
	}
	h.call(func() { h.b.setChromeFocus("siteinfo") })
	for _, want := range []string{"js", "tabs", "menu", "siteinfo"} {
		checkStep("phone non-default ArrowRight", "ArrowRight", 0, want)
	}
	for _, want := range []string{"menu", "tabs", "js", "siteinfo"} {
		checkStep("phone non-default ArrowLeft", "ArrowLeft", 0, want)
	}
	checkStep("phone non-default End", "End", 0, "menu")
	checkStep("phone non-default Home", "Home", 0, "siteinfo")
}

func TestDesktopToolbarAndStripFocusNavigation(t *testing.T) {
	srv := kbdPagesServer(t)
	h := newKbdHarness(t, srv.URL+"/one")
	h.waitFor("first page", func(b *Browser) bool { return b.cur() != nil && b.cur().title == "Page one" && !b.cur().loading })
	h.onUI(func(b *Browser) {
		b.newTab(srv.URL + "/two")
	})
	h.waitFor("second tab", func(b *Browser) bool {
		return len(b.tabs) == 2 && b.cur() != nil && b.cur().title == "Page two" && !b.cur().loading
	})
	h.onUI(func(b *Browser) { b.setChromeFocus("") })

	// Focus first toolbar button, then Shift+Tab to tab strip
	var items []string
	h.onUI(func(b *Browser) { items = b.toolbarItems() })
	if len(items) == 0 || items[0] == "addr" {
		t.Fatalf("unexpected desktop toolbarItems: %v", items)
	}
	h.key("T", platform.ModAlt|platform.ModShift)
	if f := h.expect(items[0]); f != items[0] {
		t.Fatalf("Alt+Shift+T focused %q, want %q", f, items[0])
	}
	h.key("Tab", platform.ModShift)
	if f := h.expect("tab1"); f != "tab1" {
		t.Fatalf("Shift+Tab from toolbar to strip: got %q, want tab1", f)
	}

	// Tab strip: Home, End, ArrowRight, ArrowLeft
	h.key("Home", 0)
	if f := h.expect("tab0"); f != "tab0" {
		t.Fatalf("strip Home: got %q, want tab0", f)
	}
	for _, want := range []string{"tab1", "newtab", "tabsearch", "tab0"} {
		h.key("ArrowRight", 0)
		if f := h.expect(want); f != want {
			t.Fatalf("strip ArrowRight: got %q, want %q", f, want)
		}
	}
	h.key("End", 0)
	if f := h.expect("tabsearch"); f != "tabsearch" {
		t.Fatalf("strip End: got %q, want tabsearch", f)
	}
	for _, want := range []string{"newtab", "tab1", "tab0"} {
		h.key("ArrowLeft", 0)
		if f := h.expect(want); f != want {
			t.Fatalf("strip ArrowLeft: got %q, want %q", f, want)
		}
	}

	// Tab from tab strip moves into toolbar, then across all items to page
	for _, want := range items {
		h.key("Tab", 0)
		if f := h.expect(want); f != want {
			t.Fatalf("desktop Tab: got %q, want %q", f, want)
		}
	}
	h.key("Tab", 0)
	if f := h.expect(""); f != "" {
		t.Fatalf("desktop Tab past menu: got %q, want page", f)
	}

	// Toolbar: Home, End, ArrowRight, ArrowLeft skip addr and wrap
	h.onUI(func(b *Browser) { b.setChromeFocus(items[0]) })
	h.key("End", 0)
	if f := h.expect("menu"); f != "menu" {
		t.Fatalf("desktop toolbar End: got %q, want menu", f)
	}
	h.key("Home", 0)
	if f := h.expect(items[0]); f != items[0] {
		t.Fatalf("desktop toolbar Home: got %q, want %q", f, items[0])
	}
	h.key("ArrowLeft", 0)
	if f := h.expect("menu"); f != "menu" {
		t.Fatalf("desktop toolbar ArrowLeft wrap: got %q, want menu", f)
	}
	// Shift+Tab from menu walks backwards to addr and then strip
	for i := len(items) - 2; i >= 0; i-- {
		h.key("Tab", platform.ModShift)
		if f := h.expect(items[i]); f != items[i] {
			t.Fatalf("desktop Shift+Tab %d: got %q, want %q", i, f, items[i])
		}
	}
	h.key("Tab", platform.ModShift)
	if f := h.expect("tab1"); f != "tab1" {
		t.Fatalf("desktop Shift+Tab back to strip: got %q, want tab1", f)
	}
}

// TestPhonePopItemNarrowNoOverlap checks that paintPopItem never passes a
// non-positive maxW (which disables eliding) when a long hint meets a narrow
// phone landscape column.
func TestPhonePopItemNarrowNoOverlap(t *testing.T) {
	h := startTouch(t, 1440, 720, 2.0, true, Config{})
	var elided []struct {
		s       string
		w, maxW float64
	}
	textElided = func(s string, w, maxW float64) {
		elided = append(elided, struct {
			s       string
			w, maxW float64
		}{s, w, maxW})
	}
	defer func() { textElided = nil }()
	h.call(func() {
		themeMu.Lock()
		useTheme(h.b.chromeTheme())
		p := h.b.painter(h.b.buf)
		it := popItem{
			kind:  itemAction,
			id:    "js",
			label: "JavaScript",
			hint:  "Propre au site uniquement (1)",
			sub:   true,
		}
		// Narrow 3-column landscape sheet width (240 dp)
		row := geom.RectXYWH(4, 100, 240, 48)
		h.b.paintPopItem(p, it, row, false, 0)
		themeMu.Unlock()
	})
	// The hint (225 px) exceeds the 240 dp row alongside "JavaScript" (75 px)
	// and chevron (14 px), so the hint must be elided rather than overflowing
	// or forcing negative maxW on the label.
	hintElided := false
	for _, e := range elided {
		if e.s == "Propre au site uniquement (1)" {
			hintElided = true
		}
		if e.maxW <= 0 {
			t.Errorf("elided %q with non-positive maxW %v", e.s, e.maxW)
		}
	}
	if !hintElided {
		t.Errorf("expected long hint to be elided in 240 dp column; elided=%+v", elided)
	}
}
