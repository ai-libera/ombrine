package ui

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"browser/a11y"
	"browser/assistant"
	"browser/internal/geom"
	"browser/internal/i18n"
	"browser/platform"
)

// The translation bar (translate.go): drawn by the browser under the
// toolbar (below the JavaScript or 3D bar when one shows) while the
// current tab's page has a translation:
//
//	Translated · 2,345 tokens  [French to English v] [Show original] [Always translate French] [Never translate this site] ×
//
// While a batch is with the model it says "Translating… 12 of 40". The
// language button opens a menu: the target language (the browser's
// languages and recent choices first, then all; the choice becomes the
// default), the page's language (to correct the detection), and the
// Always/Never choices (the buttons for them drop first when the window
// is narrow). Changing a language translates the page again. The first "Always translate <language>" asks first, saying
// that the text of such pages is then sent to the provider without a
// click; private windows don't offer it. Like the other bars it is
// chrome: the page can't see, style or click it, and its buttons ignore
// clicks for permInputDelay after it appears or changes.

// xlWin is the window's translation UI state (UI goroutine).
type xlWin struct {
	hover, press string
	shown        time.Time // when the bar was painted where it is now
	box          geom.Rect
	btns         []xlBtn // buttons last painted (hit-testing)
	closeR       geom.Rect
	scale        float64
	i18nGen      uint64
	tab          *tab
	sig          string // the buttons shown (a change restarts the input delay)
	confirm      *tab   // the tab whose bar asks about "Always translate"

	pop *xlPop // "Translate selection" popup (translate_pop.go)
}

// clearXLBarPainted forgets the last painted bar snapshot so any later
// appearance must repaint and wait a fresh permInputDelay.
func (b *Browser) clearXLBarPainted() {
	b.xl.shown = time.Time{}
	b.xl.box = geom.Rect{}
	b.xl.btns = nil
	b.xl.closeR = geom.Rect{}
	b.xl.scale = 0
	b.xl.i18nGen = 0
	b.xl.tab = nil
	b.xl.sig = ""
	b.xl.press = ""
}

func xlBarSameBtns(a, b []xlBtn) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].id != b[i].id || a[i].label != b[i].label || a[i].r != b[i].r {
			return false
		}
	}
	return true
}

func xlBarSig(bs []xlBtn) string {
	var sig strings.Builder
	for _, bt := range bs {
		sig.WriteString(bt.id + "|")
	}
	return sig.String()
}

// xlBtn is a bar button.
type xlBtn struct {
	id, label string
	primary   bool
	r         geom.Rect
}

// xlBarTab returns the current tab when its bar shows.
func (b *Browser) xlBarTab() *tab {
	if !b.chromeShown() {
		return nil
	}
	t := b.cur()
	if t == nil || t.xl == nil || t.xl.run == nil || t.xl.run.hidden {
		return nil
	}
	return t
}

// xlBarRect is the bar: the full width of the window, under the chrome
// and the other bars.
func (b *Browser) xlBarRect() (geom.Rect, bool) {
	if b.xlBarTab() == nil {
		return geom.Rect{}, false
	}
	y := b.chromeUIH()
	if r, ok := b.jsBarRect(); ok {
		y = r.Max.Y
	} else if r, ok := b.gpuBarRect(); ok {
		y = r.Max.Y
	} else {
		return b.scrollBarRect(b.xlBarBox(y), false), true
	}
	return b.xlBarBox(y), true
}

func (b *Browser) xlBarBox(y float64) geom.Rect {
	r := b.infoBarRect(y, false)
	if t := b.xlBarTab(); t != nil && b.uiFontSize() > phFontSize {
		msg, _ := b.xlBarState(t)
		r = b.fitBarText(r, []string{msg})
	}
	return r
}

// xlBarState returns the bar's message and buttons (full labels).
func (b *Browser) xlBarState(t *tab) (string, []xlBtn) {
	r := t.xl.run
	v := r.view()
	from := xlLangName(r.lang)
	if b.xl.confirm == t {
		return i18n.T("translate_bar.confirm_always", "Always translate {lang}? The text of {lang} pages will be sent to {provider} ({host}) without asking.", "lang", from, "provider", r.provider, "host", r.host),
			[]xlBtn{{id: "confirm", label: i18n.T("translate_bar.always", "Always translate"), primary: true}, {id: "cancel", label: i18n.T("common.cancel", "Cancel")}}
	}
	langBtn := xlBtn{id: "lang", label: i18n.T("translate_bar.lang_pair", "{from} to {to}", "from", xlFromName(r.lang), "to", langNameOfEnglish(r.to))}
	if v.err != "" && v.done == 0 {
		return v.err, []xlBtn{{id: "retry", label: i18n.T("common.retry", "Try again"), primary: true}, langBtn}
	}
	var msg string
	switch {
	case v.original:
		msg = i18n.T("translate_bar.showing_original", "Showing the original")
	case v.busy || v.pending > 0 && !v.finished:
		msg = i18n.T("translate_bar.translating", "Translating…")
		if total := v.done + v.pending; total > 1 {
			msg = i18n.T("translate_bar.translating_n", "Translating… {done} of {total}", "done", min(v.done, total), "total", total)
		}
	default:
		msg = i18n.T("translate_bar.translated", "Translated")
	}
	if tok := v.usage.InputTokens + v.usage.OutputTokens; tok > 0 {
		msg += " · " + i18n.T("translate_bar.tokens", "{n, plural, one {# token} other {# tokens}}", "n", tok)
	}
	if v.usage.Cost > 0 {
		msg += " · $" + strconv.FormatFloat(v.usage.Cost, 'f', 4, 64)
	}
	switch {
	case v.err != "":
		msg += " · " + i18n.T("translate_bar.stopped", "stopped: {reason}", "reason", v.err)
	case v.limit:
		msg += " · " + i18n.T("translate_bar.stopped_limit", "stopped: the translation limit for this page is reached")
	}
	var bs []xlBtn
	if v.err != "" {
		bs = append(bs, xlBtn{id: "retry", label: i18n.T("common.retry", "Try again"), primary: true})
	}
	bs = append(bs, langBtn)
	if v.original {
		bs = append(bs, xlBtn{id: "orig", label: i18n.T("translate_bar.show_translation", "Show translation"), primary: v.err == ""})
	} else {
		bs = append(bs, xlBtn{id: "orig", label: i18n.T("translate_bar.show_original", "Show original")})
	}
	if !b.xlPrivate(t) {
		var s assistant.Settings
		if x := b.assistApp(); x != nil {
			s = x.settings()
		}
		if s.AlwaysTranslates(r.lang) && s.TranslateAutoOK {
			bs = append(bs, xlBtn{id: "always", label: i18n.T("translate_bar.stop_always", "Stop always translating {lang}", "lang", from)})
		} else if from != xlLangName("") {
			bs = append(bs, xlBtn{id: "always", label: i18n.T("translate_bar.always_lang", "Always translate {lang}", "lang", from)})
		}
		bs = append(bs, xlBtn{id: "never", label: i18n.T("translate_bar.never_site", "Never translate this site")})
	}
	return msg, bs
}

// Keep the language menu reachable when actions overflow.
func (b *Browser) xlBarParts(p *painter, r geom.Rect, t *tab) (msg string, msgR geom.Rect, bs []xlBtn, closeR geom.Rect) {
	msg, bs = b.xlBarState(t)
	msgR, row, closeR := infoBarRows(r)
	left := msgR.Min.X + 160
	if r.H() > jsBarH {
		// Keep Cancel available even with long translated labels.
		if b.xl.confirm == t && len(bs) == 2 {
			bs[0].r, bs[1].r = infoBarButtons(p, row, bs[0].label, bs[1].label)
			return
		}
		left = row.Min.X
	}
	pad := sessionBtnPad
	for len(bs) > 0 {
		x := row.Max.X
		for i := len(bs) - 1; i >= 0; i-- {
			w := p.measure(bs[i].label) + 2*pad
			if bs[i].id == "lang" {
				w += xlChevW
			}
			if len(bs) == 1 {
				w = min(w, row.Max.X-left)
			}
			h := min(row.H(), max(row.H()-10, p.lineHeight(0)+4))
			bs[i].r = geom.RectXYWH(x-w, row.Min.Y+(row.H()-h)/2, w, h)
			x = bs[i].r.Min.X - 8
		}
		if bs[0].r.Min.X >= left || len(bs) == 1 {
			break
		}
		if pad > 6 {
			pad = 6
			continue
		}
		pad = sessionBtnPad
		if bs[len(bs)-1].id == "lang" {
			bs = bs[1:]
		} else {
			bs = bs[:len(bs)-1]
		}
	}
	if r.H() == jsBarH && len(bs) > 0 {
		msgR.Max.X = bs[0].r.Min.X - 10
	}
	return
}

// xlBarSynced reports whether the live bar matches the last painted snapshot.
func (b *Browser) xlBarSynced() bool {
	if b.xl.shown.IsZero() {
		return false
	}
	r, ok := b.xlBarRect()
	if !ok {
		return false
	}
	t := b.xlBarTab()
	_, _, bs, closeR := b.xlBarParts(b.painter(nil), r, t)
	return r == b.xl.box && t == b.xl.tab && b.scale == b.xl.scale && i18n.Generation() == b.xl.i18nGen &&
		closeR == b.xl.closeR && xlBarSig(bs) == b.xl.sig && xlBarSameBtns(bs, b.xl.btns)
}

// xlBarNeedsPaint reports whether the bar's painted bookkeeping is stale.
func (b *Browser) xlBarNeedsPaint() bool {
	r, ok := b.xlBarRect()
	if !ok {
		return !b.xl.shown.IsZero()
	}
	if b.xl.shown.IsZero() {
		return true
	}
	t := b.xlBarTab()
	_, _, bs, closeR := b.xlBarParts(b.painter(nil), r, t)
	return r != b.xl.box || t != b.xl.tab || b.scale != b.xl.scale || i18n.Generation() != b.xl.i18nGen ||
		closeR != b.xl.closeR || xlBarSig(bs) != b.xl.sig || !xlBarSameBtns(bs, b.xl.btns)
}

// xlBarHit returns the bar button at pt ("close", a button id, "").
// Action buttons hit-test only against the last painted snapshot.
func (b *Browser) xlBarHit(pt geom.Point) string {
	r, ok := b.xlBarRect()
	if !ok || !r.Contains(pt) {
		return ""
	}
	if !b.xlBarSynced() {
		if gpuBarCloseRect(r).Contains(pt) {
			return "close"
		}
		return ""
	}
	if b.xl.closeR.Contains(pt) {
		return "close"
	}
	for _, bt := range b.xl.btns {
		if bt.r.Contains(pt) {
			return bt.id
		}
	}
	return ""
}

func (b *Browser) xlBarEarly() bool {
	return !b.xlBarSynced() || time.Since(b.xl.shown) < permInputDelay
}

// xlBarMouse handles the mouse over the bar (browseMouse).
func (b *Browser) xlBarMouse(e platform.MouseEvent) bool {
	r, ok := b.xlBarRect()
	if !ok {
		if !b.xl.shown.IsZero() {
			b.clearXLBarPainted()
		}
		b.xl.hover, b.xl.press = "", ""
		return false
	}
	if !b.xlBarSynced() {
		b.xl.press = ""
		b.fxDirty()
	}
	pt := b.devPt(e.X, e.Y)
	in := e.Y >= b.ch && r.Contains(pt) && e.Kind != platform.MouseLeave
	h := ""
	if in {
		h = b.xlBarHit(pt)
	}
	if h != b.xl.hover {
		b.xl.hover = h
		b.fxDirty()
	}
	if !in {
		if e.Kind == platform.MouseUp {
			b.xl.press = ""
		}
		return false
	}
	switch e.Kind {
	case platform.MouseDown:
		if e.Button == platform.ButtonLeft {
			b.xl.press = h
			if h != "close" && h != "cancel" && b.xlBarEarly() {
				b.xl.press = ""
			}
		}
	case platform.MouseUp:
		pressed := b.xl.press
		b.xl.press = ""
		if pressed != "" && pressed == h && e.Button == platform.ButtonLeft {
			b.xlBarAction(h)
		}
	}
	return true
}

// xlBarAction runs a bar button (also from the keyboard and the
// accessibility tree).
func (b *Browser) xlBarAction(name string) {
	t := b.xlBarTab()
	if t == nil {
		return
	}
	if name != "close" && name != "cancel" && b.xlBarEarly() {
		return
	}
	b.xlBarDo(t, name)
}

// xlBarDo runs a bar action without the input delay (the language
// menu's entries).
func (b *Browser) xlBarDo(t *tab, name string) {
	if t != b.xlBarTab() {
		return
	}
	r := t.xl.run
	switch name {
	case "orig":
		b.xlShowOriginal(t, !r.view().original)
	case "lang":
		b.xlLangMenu(t, b.acc.kfocus == "xlbarlang")
	case "retry":
		b.xlRetry(t)
	case "always":
		x := b.assistApp()
		if x == nil || b.xlPrivate(t) {
			return
		}
		s := x.settings()
		if s.AlwaysTranslates(r.lang) && s.TranslateAutoOK {
			s.SetAlwaysTranslate(r.lang, false)
			_ = writeAssistSettings(x.prof.Prefs(), s)
		} else {
			b.xl.confirm = t // the notice first
			b.clearXLBarPainted()
		}
	case "confirm":
		x := b.assistApp()
		if x == nil || b.xlPrivate(t) || b.xl.confirm != t {
			return
		}
		s := x.settings()
		s.SetAlwaysTranslate(r.lang, true)
		s.TranslateAutoOK = true
		_ = writeAssistSettings(x.prof.Prefs(), s)
		b.xl.confirm = nil
		b.clearXLBarPainted()
	case "cancel":
		b.xl.confirm = nil
		b.clearXLBarPainted()
	case "never":
		x := b.assistApp()
		if x == nil || b.xlPrivate(t) {
			return
		}
		s := x.settings()
		s.SetNeverTranslate(xlSite(t.xl.info.URL), true)
		_ = writeAssistSettings(x.prof.Prefs(), s)
		b.xlStop(t)
		b.clearXLBarPainted()
	case "close":
		if b.xl.confirm == t {
			b.xl.confirm = nil
		}
		r.hidden = true
		b.clearXLBarPainted()
	default:
		return
	}
	b.xl.hover, b.xl.press = "", ""
	b.dirtyCh = true
	b.fxDirty()
}

// paintXLBar draws the bar (paintBrowse).
func (b *Browser) paintXLBar(p *painter) {
	r, ok := b.xlBarRect()
	if !ok {
		b.clearXLBarPainted()
		return
	}
	t := b.xlBarTab()
	msg, msgR, bs, closeR := b.xlBarParts(p, r, t)
	sig := xlBarSig(bs)
	gen := i18n.Generation()
	if b.xl.shown.IsZero() || r != b.xl.box || t != b.xl.tab || sig != b.xl.sig ||
		closeR != b.xl.closeR || b.scale != b.xl.scale || gen != b.xl.i18nGen || !xlBarSameBtns(bs, b.xl.btns) {
		b.xl.shown = time.Now()
		b.xl.box = r
		b.xl.tab = t
		b.xl.sig = sig
		b.xl.closeR = closeR
		b.xl.scale = b.scale
		b.xl.i18nGen = gen
		b.xl.btns = append(b.xl.btns[:0], bs...)
		b.xl.press = ""
	}
	p.rect(r, colToolbar)
	p.rect(geom.RectXYWH(r.Min.X, r.Max.Y-1, r.W(), 1), colBorder)
	// the translate glyph
	cx, cy := r.Min.X+20, msgR.Min.Y+msgR.H()/2
	p.round(geom.RectXYWH(cx-8, cy-8, 16, 16), 4, colFocus)
	ps := *p
	ps.size = 10
	ps.text("A", cx-3.4, cy+3.6, 0, colOnAccent)
	forms := []string{msg}
	if b.xl.confirm == t {
		r := t.xl.run
		from := xlLangName(r.lang)
		forms = append(forms, i18n.T("translate_bar.notice_short", "The text of {lang} pages will be sent to {provider} without asking.", "lang", from, "provider", r.provider),
			i18n.T("translate_bar.notice_shorter", "Page text will be sent to {provider} without asking.", "provider", r.provider))
	}
	if r.H() > jsBarH {
		paintInfoMessage(p, msgR, forms)
	} else {
		for _, c := range forms {
			msg = c
			if p.measure(c) <= msgR.W() {
				break
			}
		}
		if s := xlFit(p, msg, msgR.W()); s != "" {
			p.text(s, msgR.Min.X, p.baseline(msgR.Min.Y, msgR.H()), msgR.W(), colText)
		}
	}
	for _, bt := range bs {
		labelR := bt.r
		if bt.id == "lang" {
			labelR.Max.X -= xlChevW
		}
		if bt.primary {
			p.round(bt.r, 4, colFocus)
			if b.xl.hover == bt.id {
				p.round(bt.r, 4, colHover)
			}
			paintInfoLabel(p, labelR, bt.label, colOnAccent)
		} else {
			p.round(bt.r, 4, colField)
			p.strokeRound(bt.r.Inset(0.5, 0.5, 0.5, 0.5), 4, 1, colBorder)
			if b.xl.hover == bt.id {
				p.round(bt.r, 4, colHover)
			}
			paintInfoLabel(p, labelR, bt.label, colLink)
		}
		if bt.id == "lang" {
			// the drop-down chevron
			cx, cy := bt.r.Max.X-sessionBtnPad-4, bt.r.Min.Y+bt.r.H()/2
			p.line(cx-4, cy-2, cx, cy+2, 1.5, colLink)
			p.line(cx, cy+2, cx+4, cy-2, 1.5, colLink)
		}
		if b.acc.kfocus == "xlbar"+bt.id {
			paintOuterFocusRing(p, bt.r)
		}
	}
	if b.xl.hover == "close" {
		p.round(closeR, jsBarCloseW/2, colHover)
	}
	p.cross(closeR.Min.X+closeR.W()/2, closeR.Min.Y+closeR.H()/2, 4, 1.4, colTextDim)
	if b.acc.kfocus == "xlbarclose" {
		p.strokeRound(closeR.Inset(-1, -1, -1, -1), jsBarCloseW/2+1, 2, colFocus)
	}
}

// xlFit returns s, or its longest prefix ending at a word boundary that
// fits in w with "…" ("" when nothing fits).
func xlFit(p *painter, s string, w float64) string {
	if p.measure(s) <= w {
		return s
	}
	words := strings.Fields(s)
	for n := len(words) - 1; n > 0; n-- {
		c := strings.Join(words[:n], " ") + "…"
		if p.measure(c) <= w {
			return c
		}
	}
	return ""
}

// xlBarItems are the bar's keyboard focus items (focus.go infobarItems).
func (b *Browser) xlBarItems() []string {
	r, ok := b.xlBarRect()
	if !ok {
		return nil
	}
	_, _, bs, _ := b.xlBarParts(b.painter(nil), r, b.xlBarTab())
	var out []string
	for _, bt := range bs {
		out = append(out, "xlbar"+bt.id)
	}
	return append(out, "xlbarclose")
}

// isXLBarItem reports a bar focus item.
func isXLBarItem(name string) bool { return strings.HasPrefix(name, "xlbar") }

// Accessibility tree ids of the bar and the popup.
const (
	axXLBar      a11y.NodeID = 80
	axXLBarClose a11y.NodeID = 81
	axXLBarBtn   a11y.NodeID = 82 // + index (at most 5)
)

// xlBarAXNodes adds the bar (and the selection popup) to the chrome tree
// (buildChrome); its buttons activate through chromeActivate ("xlbar" +
// id).
func (b *Browser) xlBarAXNodes(btn axBtnFunc, kids []a11y.NodeID, rest []a11y.Node) ([]a11y.NodeID, []a11y.Node) {
	kids, rest = b.xlPopAXNodes(btn, kids, rest) // translate_pop.go
	r, ok := b.xlBarRect()
	if !ok {
		return kids, rest
	}
	t := b.xlBarTab()
	msg, _, bs, closeR := b.xlBarParts(b.painter(nil), r, t)
	bar := a11y.Node{ID: axXLBar, Parent: axWindow, Role: a11y.RoleToolbar, Name: msg,
		NameFrom: a11y.NameFromAttribute, States: a11y.StateShowing | a11y.StateHorizontal, Bounds: b.dev(r)}
	var nodes []a11y.Node
	for i, bt := range bs {
		if i >= 5 {
			break
		}
		name := bt.label
		if bt.id == "lang" {
			name = i18n.T("translate_bar.languages_name", "Languages: {label}", "label", bt.label)
		}
		nodes = append(nodes, btn(axXLBarBtn+a11y.NodeID(i), "xlbar"+bt.id, name, true, bt.r))
	}
	nodes = append(nodes, btn(axXLBarClose, "xlbarclose", i18n.T("common.close", "Close"), true, closeR))
	for i := range nodes {
		nodes[i].Parent = axXLBar
		bar.Children = append(bar.Children, nodes[i].ID)
	}
	return append(kids, axXLBar), append(append(rest, bar), nodes...)
}

// xlChevW is the room for the language button's chevron.
const xlChevW = 14

// xlFromName names the page's language on the language button.
func xlFromName(tag string) string {
	if n := langLabel(tag); n != "" {
		return n
	}
	return i18n.T("translate_bar.unknown_language", "Unknown language")
}

// xlLangMenu opens the language button's menu.
func (b *Browser) xlLangMenu(t *tab, keyboard bool) {
	r, ok := b.xlBarRect()
	if !ok || t.xl == nil || t.xl.run == nil {
		return
	}
	run := t.xl.run
	var anchor geom.Rect
	_, _, bs, _ := b.xlBarParts(b.painter(nil), r, t)
	for _, bt := range bs {
		if bt.id == "lang" {
			anchor = bt.r
		}
	}
	if anchor.Empty() {
		anchor = geom.RectXYWH(r.Min.X+38, r.Min.Y, 160, r.H())
	}
	check := func(on bool) string {
		if on {
			return "✓"
		}
		return ""
	}
	target := func(tag string) menuEntry {
		return menuEntry{label: langLabel(tag), hint: check(assistant.LanguageName(tag) == run.to),
			act: func() { b.xlSetTarget(t, tag) }}
	}
	var es []menuEntry
	_, all := b.xlBarState(t)
	for _, bt := range all {
		if (bt.id == "orig" || bt.id == "retry") && !slices.ContainsFunc(bs, func(v xlBtn) bool { return v.id == bt.id }) {
			es = append(es, menuEntry{label: bt.label, act: func() { b.xlBarDo(t, bt.id) }})
		}
	}
	if len(es) > 0 {
		es = append(es, menuEntry{sep: true})
	}
	es = append(es, menuEntry{label: i18n.T("translate_bar.translate_into", "Translate into"), disabled: true, bold: true})
	top := b.xlTargets()
	for _, tag := range top {
		es = append(es, target(tag))
	}
	es = append(es, menuEntry{label: i18n.T("translate_bar.more_languages", "More languages"), sub: func() []menuEntry {
		var out []menuEntry
		for _, l := range assistant.Languages {
			out = append(out, target(l.Tag))
		}
		return out
	}})
	es = append(es, menuEntry{sep: true}, menuEntry{label: i18n.T("translate_bar.page_language", "Page language: {lang}", "lang", xlFromName(run.lang)), sub: func() []menuEntry {
		var out []menuEntry
		cur := assistant.LanguageTag(run.lang)
		if d := assistant.LanguageTag(t.xl.info.Lang); d != "" {
			out = append(out, menuEntry{label: i18n.T("translate_bar.detected", "Detected: {lang}", "lang", langName(d)), hint: check(d == cur),
				act: func() { b.xlSetSource(t, d) }}, menuEntry{sep: true})
		}
		for _, l := range assistant.Languages {
			tag := l.Tag
			out = append(out, menuEntry{label: langLabel(tag), hint: check(tag == cur), act: func() { b.xlSetSource(t, tag) }})
		}
		return out
	}})
	if !b.xlPrivate(t) {
		es = append(es, menuEntry{sep: true})
		from := xlLangName(run.lang)
		if assistant.LanguageName(run.lang) != "" {
			var s assistant.Settings
			if x := b.assistApp(); x != nil {
				s = x.settings()
			}
			es = append(es, menuEntry{label: i18n.T("translate_bar.always_lang", "Always translate {lang}", "lang", from), hint: check(s.AlwaysTranslates(run.lang) && s.TranslateAutoOK),
				act: func() { b.xlBarDo(t, "always") }})
		}
		es = append(es, menuEntry{label: i18n.T("translate_bar.never_site", "Never translate this site"), act: func() { b.xlBarDo(t, "never") }})
	}
	b.openMenu(es, anchor, false, keyboard)
}
