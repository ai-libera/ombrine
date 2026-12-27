package ui

import (
	"context"
	htmltemplate "html/template"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"browser/engine"
	"browser/internal/i18n"
	"browser/profile"
)

// Memory Saver: background tabs not used for Prefs.MemorySaverMinutes
// (or, under memory pressure, the least recently used one per check) are
// discarded: their engine page (DOM, layout, scripts, images, frame) is
// closed and replaced by an empty placeholder page, and the tab keeps its
// title, favicon, URL, zoom, scroll position and bounded form, media
// and history state. Activating the tab loads the URL again and restores
// that state once the document has loaded (silently: no notice each
// time a discarded tab comes back). The page's back/forward cache goes
// with it (the engine evicts a closed page's cached documents), so Back
// in a reloaded tab fetches the previous page again.
//
// Never discarded: the active tab, tabs that play or recently played
// audio, tabs with protected or unidentifiable edits, POST results,
// tabs showing a dialog, unresponsive or internal (about:) pages, and
// pinned tabs when Prefs.MemorySaverKeepPinned.

// discardState is what a discarded tab remembers of its page.
type discardState struct {
	url, title       string
	at               time.Time
	scrollX, scrollY float64
	controls         []savedControl
	media            []savedMedia
	native           *engine.DiscardState
	// restored: a tab of a restored session (or reopened window) that
	// has not loaded yet (sessionrestore.go); shown like a loaded tab
	restored bool
}

const (
	maxSavedControls = 500
	maxStateNodes    = 200000 // DOM nodes walked to save or restore state
	audibleProtect   = time.Minute
)

// discardCheckEvery is how often the memory saver looks at the tabs
// (tabStrip.checkEvery and discardAfter override it and the pref in tests).
var (
	discardCheckEvery = 15 * time.Second
	memPressure       = processMemoryPressure
)

type memSaverPrefs struct {
	on         bool
	after      time.Duration
	keepPinned bool
}

func (b *Browser) memSaverPrefs() memSaverPrefs {
	p := profile.DefaultPrefs()
	if b.prof != nil {
		p = b.prof.Prefs().Get()
	}
	ms := memSaverPrefs{on: p.MemorySaver, after: time.Duration(p.MemorySaverMinutes) * time.Minute, keepPinned: p.MemorySaverKeepPinned}
	if b.tx.discardAfter > 0 {
		ms.after = b.tx.discardAfter
	}
	return ms
}

// processMemoryPressure reports whether the process is under memory pressure
// (live Go heap above 3/4 of the soft memory limit, or decoded images above
// 3/4 of the process image budget).
func processMemoryPressure() bool { return engine.MemoryPressure() }

// discardable reports whether t may be discarded now.
func (b *Browser) discardable(t *tab, ms memSaverPrefs) bool {
	if t == b.cur() || t.x.disc != nil || t.dialog != nil || t.hung {
		return false
	}
	if t.x.audible || time.Since(t.x.audibleAt) < audibleProtect {
		return false
	}
	if t.x.pinned && ms.keepPinned {
		return false
	}
	u, err := url.Parse(t.url)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "file") {
		return false
	}
	if i := t.x.sessIdx; i >= 0 && i < len(t.x.sess) && t.x.sess[i].Post {
		return false // a form result: reloading it would need the form sent again
	}
	return true
}

// trimLiveTabs also runs on activation, independently of idle expiry.
// Leave protected pages live. Retry after loads settle or an inspection
// fails, with at most four concurrent budget checks per window.
func (b *Browser) trimLiveTabs(now time.Time) {
	b.tx.nextTrim = time.Time{}
	if len(b.tabs) <= liveTabTarget {
		return
	}
	excess := b.liveTabs() - liveTabTarget
	if excess <= 0 {
		return
	}
	b.tx.nextTrim = now.Add(250 * time.Millisecond)
	ms := b.memSaverPrefs()
	var oldest *tab
	pending := 0
	for _, t := range b.tabs {
		if t.x.checking {
			pending++
			if pending >= min(4, excess) {
				return
			}
			continue
		}
		if t.loading || now.Before(t.x.retryAfter) || !b.discardable(t, ms) {
			continue
		}
		if oldest == nil || t.x.lastActive.Before(oldest.x.lastActive) {
			oldest = t
		}
	}
	if oldest != nil {
		oldest.x.retryAfter = now.Add(discardCheckEvery)
		b.tryDiscard(oldest)
	}
}

func (t *tab) cancelDiscard() {
	if t.x.stopCheck != nil {
		t.x.stopCheck()
	}
}

// tickMemorySaver discards idle background tabs (UI ticker).
func (b *Browser) tickMemorySaver() {
	now := time.Now()
	if !b.tx.nextTrim.IsZero() && !now.Before(b.tx.nextTrim) {
		b.trimLiveTabs(now)
	}
	every := discardCheckEvery
	if b.tx.checkEvery > 0 {
		every = b.tx.checkEvery
	}
	if now.Sub(b.tx.lastCheck) < every {
		return
	}
	b.tx.lastCheck = now
	ms := b.memSaverPrefs()
	if !ms.on {
		return
	}
	pressure := memPressure()
	var cands []*tab
	for _, t := range b.tabs {
		if t.x.checking || !b.discardable(t, ms) {
			continue
		}
		if pressure || now.Sub(t.x.lastActive) >= ms.after {
			cands = append(cands, t)
		}
	}
	if pressure {
		sort.SliceStable(cands, func(i, j int) bool { return cands[i].x.lastActive.Before(cands[j].x.lastActive) })
		var idle []*tab
		for _, t := range cands {
			if now.Sub(t.x.lastActive) >= ms.after {
				idle = append(idle, t)
			}
		}
		if len(idle) == 0 && len(cands) > 0 {
			idle = cands[:1] // the least recently used one
		}
		cands = idle
	}
	for _, t := range cands {
		b.tryDiscard(t)
	}
}

// tryDiscard checks t's page for unsaved form input and saves its state
// on a goroutine, then discards it on the UI goroutine if it still
// qualifies.
func (b *Browser) tryDiscard(t *tab) {
	p, active, private := t.page, t.x.lastActive, b.isTabPrivate(t)
	t.x.checking = true
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	t.x.stopCheck = cancel
	go func() {
		defer cancel()
		var once sync.Once
		finish := func(st *discardState) {
			once.Do(func() {
				done := make(chan struct{})
				t.postUser(func(b *Browser) {
					defer close(done)
					t.x.checking = false
					t.x.stopCheck = nil
					if st == nil || ctx.Err() != nil || t.page != p || t.x.lastActive != active ||
						b.isTabPrivate(t) != private || t.url != st.url || t.loading ||
						b.tabIndex(t) < 0 || !b.discardable(t, b.memSaverPrefs()) {
						return
					}
					b.discard(t, *st)
				})
				// Keep the inspected document stable until the UI takes it or
				// the deadline invalidates the snapshot. Never wait on the UI indefinitely.
				if st != nil {
					select {
					case <-done:
					case <-ctx.Done():
					}
				}
			})
		}
		p.Do(ctx, func(d *engine.Doc) {
			if ctx.Err() != nil {
				return
			}
			if st, ok := captureDocState(d, private); ok {
				finish(&st)
			}
		})
		finish(nil)
	}()
}

// discard replaces t's page by a placeholder (UI goroutine).
func (b *Browser) discard(t *tab, st discardState) {
	st.url, st.title, st.at = t.url, t.title, time.Now()
	b.closeInspectDock(t)
	old := t.page
	t.x.pageGen.Add(1) // late frames of the old page are ignored
	t.page = b.placeholderPage(t)
	b.closePage(old, nil)
	t.loading, t.status, t.hung = false, "", false
	t.x.audible = false
	t.x.disc = &st
	b.clearTabReloadBars(t)
	t.x.retryAfter = time.Time{}
	t.mu.Lock()
	t.snap = nil
	t.mu.Unlock()
	delete(b.ph.sw.thumbs, t)
	b.dirtyCh = true
	b.tx.ovDirty = true
}

// discardTab discards t at once if it qualifies, without the idle time
// (tests, tooling); it reports whether a discard was started.
func (b *Browser) discardTab(t *tab) bool {
	if t.x.checking || !b.discardable(t, b.memSaverPrefs()) {
		return false
	}
	b.tryDiscard(t)
	return true
}

// A closed page rejects posted work and keeps callers that address all
// tabs safe. It has no profile, callbacks or running event loop.
func (b *Browser) placeholderPage(_ *tab) *engine.Page {
	if b.tx.placeholder == nil {
		p := engine.NewPage(engine.Config{Width: 16, Height: 16, Fonts: b.fonts})
		p.Close()
		b.tx.placeholder = p
	}
	return b.tx.placeholder
}

// restoreDiscarded gives a discarded tab a new page, loads its URL and
// restores the saved state when the document has loaded (UI goroutine,
// from tabActivated before the page is shown).
func (b *Browser) restoreDiscarded(t *tab) {
	d := t.x.disc
	t.x.disc = nil
	old := t.page
	t.page = b.newEnginePage(t)
	b.closePage(old, nil)
	b.clearTabReloadBars(t)
	t.x.muteSent = 0
	b.syncMute(t)
	t.loading, t.loadStart = true, time.Now()
	if d.native != nil {
		t.page.RestoreDiscard(t.x.sess, t.x.sessIdx, *d.native, func(doc *engine.Doc) { applyDocState(doc, d) })
	} else if !b.restoreSavedHistoryAt(t, t.x.sess, t.x.sessIdx, d.url, d.scrollX, d.scrollY) {
		t.page.NavigateRestore(d.url, d.scrollX, d.scrollY)
	}
}

// ---------------------------------------------------------------------------
// about:settings section

func init() {
	engine.RegisterSettingsSection(engine.SettingsSection{
		ID: "performance", Title: "Performance", TitleMsg: i18n.M("settings.section.performance", "Performance"), Order: 450, // i18n:ignore: Title (TitleMsg is shown)
		Render: func(c *engine.SettingsContext) htmltemplate.HTML {
			var sb strings.Builder
			_ = perfTemplate.Execute(&sb, map[string]any{"C": c, "P": c.Prefs.Get(), "Mins": memSaverChoices(c.Prefs.Get().MemorySaverMinutes),
				"BF": engine.BFCacheSettingsRow(c)}) // engine/settings_bfcache.go
			return htmltemplate.HTML(sb.String())
		},
		Action: func(c *engine.SettingsContext, f url.Values) string {
			err := c.Prefs.Update(func(p *profile.Prefs) {
				p.MemorySaver = f.Get("memsaver") != ""
				p.MemorySaverKeepPinned = f.Get("keeppinned") != ""
				if m, err := strconv.Atoi(f.Get("minutes")); err == nil && m >= profile.MinMemorySaverMinutes && m <= profile.MaxMemorySaverMinutes {
					p.MemorySaverMinutes = m
				}
			})
			if err == nil {
				err = engine.BFCacheSettingsSave(c, f)
			}
			if err != nil {
				return i18n.T("settings.performance.save_failed", "Settings could not be saved: {error}", "error", err.Error())
			}
			return i18n.T("settings.performance.saved", "Settings saved.")
		},
	})
}

type minuteChoice struct {
	V   int
	L   string
	Sel bool
}

func memSaverChoices(cur int) []minuteChoice {
	var out []minuteChoice
	found := false
	for _, m := range []int{5, 15, 30, 60, 120, 240, 480} {
		l := i18n.T("settings.performance.minutes", "{n, plural, one {# minute} other {# minutes}}", "n", m)
		if m >= 60 {
			l = i18n.T("settings.performance.hours", "{n, plural, one {# hour} other {# hours}}", "n", m/60)
		}
		out = append(out, minuteChoice{V: m, L: l, Sel: m == cur})
		found = found || m == cur
	}
	if !found {
		out = append(out, minuteChoice{V: cur, L: i18n.T("settings.performance.minutes", "{n, plural, one {# minute} other {# minutes}}", "n", cur), Sel: true})
	}
	return out
}

var perfTemplate = htmltemplate.Must(htmltemplate.New("perf").Funcs(i18n.Funcs()).Parse(`<form action="about:settings" method="get" data-apply="change">{{.C.Hidden}}
<div class="opt"><span class="lab">{{T "settings.performance.memsaver" "Memory Saver"}}<div class="desc">{{T "settings.performance.memsaver_desc" "Frees memory from tabs you have not used for a while. They reload when you go back to them; tabs playing audio or with text typed into a form are kept."}}</div></span><input type="checkbox" name="memsaver"{{if .P.MemorySaver}} checked{{end}}></div>
<div class="opt"><span class="lab">{{T "settings.performance.discard_after" "Discard tabs not used for"}}</span><select name="minutes">{{range .Mins}}<option value="{{.V}}"{{if .Sel}} selected{{end}}>{{.L}}</option>{{end}}</select></div>
<div class="opt"><span class="lab">{{T "settings.performance.keep_pinned" "Keep pinned tabs active"}}</span><input type="checkbox" name="keeppinned"{{if .P.MemorySaverKeepPinned}} checked{{end}}></div>
{{.BF}}
</form>`))
