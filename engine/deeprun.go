package engine

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"html"
	"image"
	"strconv"
	"strings"
	"time"

	"browser/dom"
	"browser/internal/deeprun"
	"browser/internal/geom"
	"browser/internal/i18n"
	"browser/layout"
	"browser/platform"
	"browser/profile"
)

// Native engine host for "Deep run" (internal/deeprun), playable on
// about:ombrine and on top-level offline network error pages.
//
// Security and resource guarantees:
//   - Internal and error pages run with no JavaScript realm (nullWindow,
//     opaque origin). The game runs purely in Go inside the engine, makes
//     zero network requests, and is attached only to top-level about:ombrine
//     and offline connection-error documents (never web pages or iframes).
//   - Rendering paints directly into a single pre-allocated 480x220
//     *image.RGBA exposed through resource.Provider.Canvas (the same
//     script-free path used by the built-in PDF viewer), avoiding any
//     per-frame heap allocations or DOM relayouts during active play.
//   - Pacing is bounded at 60 fps in GUI mode (12.5 fps in engine text
//     mode) and driven through docState.nextWake / Page.wantsFrame; when
//     ready, paused, game over, hidden, or scrolled off-screen, no timer is
//     armed and the loop uses zero CPU.
//   - Best score is stored locally in profile prefs ("deepRun" extra
//     section), never cleared with site data, and never saved in private
//     windows.

const (
	deepRunPrefsKey     = "deepRun"
	maxDeepRunBest      = 1_000_000_000
	deepRunGUIInterval  = time.Second / 60 // 60 fps ceiling
	deepRunTextInterval = 80 * time.Millisecond
	deepRunCanvasID     = "deeprun-canvas"
	deepRunASCIIID      = "deeprun-ascii"
	deepRunStatusID     = "deeprun-status"
	deepRunPlayID       = "deeprun-play"
	deepRunScoreID      = "deeprun-score"
	deepRunSectionID    = "deeprun-section"
	deepRunDefaultSeed  = uint64(0x4f6d6272696e6501)
)

type deepRunPrefs struct {
	Best int `json:"best,omitempty"`
}

// LoadDeepRunBest returns the locally stored best score (metres) for prof.
// Private profiles and nil profiles always return 0.
func LoadDeepRunBest(prof *profile.Profile) int {
	if prof == nil || prof.Private() || prof.Prefs() == nil {
		return 0
	}
	raw := prof.Prefs().Extra(deepRunPrefsKey)
	if len(raw) == 0 {
		return 0
	}
	var p deepRunPrefs
	if json.Unmarshal(raw, &p) != nil || p.Best <= 0 {
		return 0
	}
	if p.Best > maxDeepRunBest {
		return maxDeepRunBest
	}
	return p.Best
}

// SaveDeepRunBest persists best (metres) locally in prof's preferences if
// it beats the stored value. Private profiles never save.
func SaveDeepRunBest(prof *profile.Profile, best int) {
	if prof == nil || prof.Private() || prof.Prefs() == nil || best <= 0 {
		return
	}
	if best > maxDeepRunBest {
		best = maxDeepRunBest
	}
	if best <= LoadDeepRunBest(prof) {
		return
	}
	data, err := json.Marshal(deepRunPrefs{Best: best})
	if err != nil {
		return
	}
	_ = prof.Prefs().SetExtra(deepRunPrefsKey, data)
}

func deepRunRandomSeed() uint64 {
	var b [8]byte
	if _, err := rand.Read(b[:]); err == nil {
		if s := binary.LittleEndian.Uint64(b[:]); s != 0 {
			return s
		}
	}
	return deepRunDefaultSeed
}

// deepRunHost connects one internal/error document to its Deep run game.
// All fields are owned by the page's event-loop goroutine.
type deepRunHost struct {
	ds         *docState
	g          *deeprun.Game
	rend       *deeprun.Renderer
	img        *image.RGBA
	ascii      *deeprun.ASCIIGrid
	bound      bool
	canvasNode *dom.Node
	asciiNode  *dom.Node
	statusNode *dom.Node
	playNode   *dom.Node
	scoreNode  *dom.Node

	lastStep   time.Time
	nextTick   time.Time
	gameOverAt time.Time
	lastState  deeprun.State
	lastBest   int
	ticks      uint64
	closed     bool
}

func (ds *docState) attachDeepRun() {
	if ds == nil || ds.parent != nil || ds.unloaded {
		return
	}
	best := LoadDeepRunBest(ds.p.cfg.Profile)
	g := deeprun.New(deepRunRandomSeed(), best)
	g.ReducedMotion = ds.p.mediaPrefs.ReducedMotion
	h := &deepRunHost{
		ds:        ds,
		g:         g,
		lastState: g.State,
		lastBest:  best,
	}
	if ds.textMode {
		h.ascii = &deeprun.ASCIIGrid{}
	} else {
		h.rend = deeprun.NewRenderer()
		h.img = image.NewRGBA(image.Rect(0, 0, deeprun.CanvasW, deeprun.CanvasH))
		h.rend.Render(h.img, g)
	}
	ds.game = h
}

func (h *deepRunHost) bind() bool {
	if h == nil || h.closed || h.ds == nil || h.ds.unloaded || h.ds.doc == nil {
		return false
	}
	if h.bound && ((h.canvasNode != nil && h.canvasNode.IsConnected()) || (h.asciiNode != nil && h.asciiNode.IsConnected())) {
		return true
	}
	doc := h.ds.doc
	h.canvasNode = doc.GetElementByID(deepRunCanvasID)
	h.asciiNode = doc.GetElementByID(deepRunASCIIID)
	h.statusNode = doc.GetElementByID(deepRunStatusID)
	h.playNode = doc.GetElementByID(deepRunPlayID)
	h.scoreNode = doc.GetElementByID(deepRunScoreID)
	h.bound = h.canvasNode != nil || h.asciiNode != nil
	return h.bound
}

// canvas implements resource.Provider.Canvas for #deeprun-canvas.
func (h *deepRunHost) canvas(n *dom.Node) (*image.RGBA, bool) {
	if h == nil || h.closed || h.img == nil || n == nil {
		return nil, false
	}
	if !h.bind() || n != h.canvasNode {
		return nil, false
	}
	return h.img, true
}

func (h *deepRunHost) frameInterval() time.Duration {
	if h.ds != nil && h.ds.textMode {
		return deepRunTextInterval
	}
	return deepRunGUIInterval
}

// running reports whether the game is actively swimming and visible.
func (h *deepRunHost) running() bool {
	return h != nil && !h.closed && h.ds != nil && !h.ds.unloaded && !h.ds.p.hidden && h.g.State == deeprun.StatePlaying
}

// nextWake returns the remaining wait until the next game frame, or
// (0, false) when paused, ready, game over, hidden, or closed (zero CPU).
func (h *deepRunHost) nextWake(now time.Time) (time.Duration, bool) {
	if !h.running() {
		return 0, false
	}
	if h.nextTick.IsZero() {
		return 0, true
	}
	d := h.nextTick.Sub(now)
	if d < 0 {
		d = 0
	}
	return d, true
}

// due reports whether a game frame should step and paint now.
func (h *deepRunHost) due(now time.Time) bool {
	if !h.running() {
		return false
	}
	return h.nextTick.IsZero() || !now.Before(h.nextTick)
}

// canvasVisible reports whether #deeprun-canvas intersects the current viewport.
func (h *deepRunHost) canvasVisible(tree *layout.Tree) bool {
	if h.ds.textMode || tree == nil || !h.bind() || h.canvasNode == nil {
		return true
	}
	b, ok := tree.BorderBox(h.canvasNode)
	if !ok {
		return false
	}
	vw, vh := float64(h.ds.p.devW)/h.ds.p.dpr, float64(h.ds.p.devH)/h.ds.p.dpr
	vp := geom.RectXYWH(h.ds.scrollX, h.ds.scrollY, vw, vh)
	return b.Min.X < vp.Max.X && b.Max.X > vp.Min.X && b.Min.Y < vp.Max.Y && b.Max.Y > vp.Min.Y
}

// stepAndPaint advances the game simulation on a rendering step when due.
// In GUI mode during active play it performs zero DOM mutations and zero
// per-frame heap allocations.
func (h *deepRunHost) stepAndPaint(now time.Time) {
	if !h.due(now) {
		return
	}
	if !h.bind() {
		return
	}
	// Pause automatically when the player scrolls the canvas completely out of view.
	if h.ds.tree != nil && !h.canvasVisible(h.ds.tree) {
		h.pause()
		return
	}
	dt := h.frameInterval().Seconds()
	if !h.lastStep.IsZero() {
		dt = now.Sub(h.lastStep).Seconds()
	}
	h.lastStep = now
	h.nextTick = now.Add(h.frameInterval())
	h.ticks++

	h.g.Step(dt)

	if h.ds.textMode {
		h.paintASCII()
	} else if h.rend != nil && h.img != nil {
		h.rend.Render(h.img, h.g)
		h.ds.p.dirty = true
	}

	if h.g.State == deeprun.StateGameOver && h.lastState != deeprun.StateGameOver {
		h.gameOverAt = now
		h.nextTick = time.Time{}
		h.persistBest()
		h.syncDOM()
	} else if h.g.State != h.lastState {
		h.syncDOM()
	} else if h.ds.textMode {
		h.syncScoreDOM()
	}
	h.lastState = h.g.State
}

func (h *deepRunHost) paintNow() {
	if h == nil || h.closed || h.ds == nil || h.ds.unloaded {
		return
	}
	if h.ds.textMode {
		h.paintASCII()
	} else if h.rend != nil && h.img != nil {
		h.rend.Render(h.img, h.g)
		h.ds.p.dirty = true
	}
}

func (h *deepRunHost) paintASCII() {
	if !h.bind() || h.asciiNode == nil || h.ascii == nil {
		return
	}
	deeprun.RenderASCII(h.g, h.ascii)
	h.asciiNode.SetTextContent(h.ascii.String())
	h.ds.p.dirty = true
}

func (h *deepRunHost) persistBest() {
	if h.g.Best > h.lastBest {
		h.lastBest = h.g.Best
		SaveDeepRunBest(h.ds.p.cfg.Profile, h.g.Best)
	}
}

func (h *deepRunHost) press() {
	if h == nil || h.closed || h.ds == nil || h.ds.unloaded || h.ds.p.hidden {
		return
	}
	now := time.Now()
	if h.g.State == deeprun.StateGameOver && !h.gameOverAt.IsZero() {
		h.g.AdvanceGameOver(now.Sub(h.gameOverAt).Seconds())
	}
	prev := h.g.State
	if !h.g.Press() {
		return
	}
	if h.g.State == deeprun.StatePlaying {
		if prev != deeprun.StatePlaying {
			h.lastStep = now
			h.nextTick = now.Add(h.frameInterval())
		}
	}
	h.paintNow()
	if h.g.State != prev {
		h.lastState = h.g.State
		h.syncDOM()
	}
}

func (h *deepRunHost) pause() {
	if h == nil || h.closed || h.g.State != deeprun.StatePlaying {
		return
	}
	h.g.Pause()
	h.nextTick = time.Time{}
	h.lastState = h.g.State
	h.persistBest()
	h.paintNow()
	h.syncDOM()
}

func (h *deepRunHost) setHidden(hidden bool) {
	if h == nil || h.closed {
		return
	}
	if hidden {
		h.pause()
	} else {
		h.paintNow()
	}
}

func (h *deepRunHost) setReducedMotion(on bool) {
	if h == nil || h.closed {
		return
	}
	h.g.ReducedMotion = on
	h.paintNow()
}

func (h *deepRunHost) close() {
	if h == nil || h.closed {
		return
	}
	h.closed = true
	h.persistBest()
	h.g.Pause()
	h.nextTick = time.Time{}
}

func (h *deepRunHost) syncScoreDOM() {
	if !h.bind() || h.scoreNode == nil {
		return
	}
	h.scoreNode.SetTextContent(deepRunScoreSummary(h.g.Score(), h.g.Best, h.g.State != deeprun.StateReady))
}

func (h *deepRunHost) syncDOM() {
	if !h.bind() {
		return
	}
	if h.statusNode != nil {
		h.statusNode.SetTextContent(deepRunStatusText(h.g.State, h.g.Score(), h.g.Best))
		if h.g.State == deeprun.StatePlaying {
			h.statusNode.SetAttribute("class", "deeprun-status playing")
		} else {
			h.statusNode.SetAttribute("class", "deeprun-status")
		}
	}
	if h.playNode != nil {
		h.playNode.SetTextContent(deepRunButtonText(h.g.State, h.ds.textMode))
	}
	h.syncScoreDOM()
	h.ds.p.dirty = true
}

// onMouseDown handles immediate press on #deeprun-canvas so mouse clicks
// and touch taps respond on press without starting text selection.
func (h *deepRunHost) onMouseDown(target *dom.Node) bool {
	if h == nil || h.closed || target == nil || !h.bind() {
		return false
	}
	if h.canvasNode != nil && (target == h.canvasNode || h.canvasNode.IsInclusiveAncestorOf(target)) {
		h.ds.focus(h.canvasNode, false)
		h.press()
		return true
	}
	return false
}

// onTouchStart handles immediate taps on #deeprun-canvas during active play
// so rapid touch taps swim with zero gesture-recognition delay and never pan
// or zoom the page. While ready, paused, or game over, touchstart returns
// false so vertical page scrolling over the canvas still works; a real tap
// then reaches onMouseDown via Page.Tap.
func (h *deepRunHost) onTouchStart(target *dom.Node) bool {
	if h == nil || h.closed || target == nil || !h.bind() {
		return false
	}
	if h.g.State != deeprun.StatePlaying {
		return false
	}
	if h.canvasNode != nil && (target == h.canvasNode || h.canvasNode.IsInclusiveAncestorOf(target)) {
		h.ds.focus(h.canvasNode, false)
		h.press()
		return true
	}
	return false
}

// onClick handles trusted activation of the #deeprun-play button via
// dom.ActivationHook (forms.go).
func (h *deepRunHost) onClick(target *dom.Node) bool {
	if h == nil || h.closed || target == nil || !h.bind() {
		return false
	}
	for n := target; n != nil; n = n.Parent {
		if n == h.playNode {
			if h.canvasNode != nil {
				h.ds.focus(h.canvasNode, false)
			}
			h.press()
			return true
		}
	}
	return false
}

// onCanvasClick handles assistive-technology (a11y.DoDefault) and
// synthetic clicks (Detail == 0) on #deeprun-canvas, which does not
// fire dom.ActivationHook (input.go). Real mouse presses (Detail >= 1)
// were already handled on MouseDown.
func (h *deepRunHost) onCanvasClick(target *dom.Node, d *MouseDetail) bool {
	if h == nil || h.closed || target == nil || !h.bind() || h.canvasNode == nil {
		return false
	}
	if target != h.canvasNode && !h.canvasNode.IsInclusiveAncestorOf(target) {
		return false
	}
	if d == nil || d.Detail == 0 {
		h.press()
	}
	return true
}

// onKey handles keyboard controls for Deep run while never stealing keys
// from links, buttons, audio controls, or form fields outside the game.
func (h *deepRunHost) onKey(focused *dom.Node, k platform.KeyEvent) bool {
	if h == nil || h.closed || k.Mods.Ctrl() || k.Mods.Alt() || k.Mods.Meta() {
		return false
	}
	if !h.bind() {
		return false
	}
	// Never hijack focus on interactive controls outside the canvas (e.g.
	// Try again link, Skip link, about:ombrine <audio>, nav links).
	if focused != nil && focused != h.canvasNode {
		if focused.IsHTMLElement("a") || focused.IsHTMLElement("button") ||
			focused.IsHTMLElement("input") || focused.IsHTMLElement("select") ||
			focused.IsHTMLElement("textarea") || focused.IsHTMLElement("audio") ||
			focused.IsHTMLElement("video") || focused.IsHTMLElement("summary") {
			return false
		}
		// Allow unfocused page / body / html / game container.
		body := h.ds.doc.Body()
		root := h.ds.doc.DocumentElement()
		sec := h.ds.doc.GetElementByID(deepRunSectionID)
		if focused != body && focused != root && (sec == nil || !sec.IsInclusiveAncestorOf(focused)) {
			return false
		}
	}
	switch k.Key {
	case " ", "ArrowUp":
		if k.Mods.Shift() {
			return false // preserve Shift+Space page-up scrolling and Shift+ArrowUp selection
		}
		if k.Repeat {
			return true // consume held key repeat so the page does not scroll
		}
		if h.canvasNode != nil {
			if h.ds.doc.Focused() != h.canvasNode {
				h.ds.focus(h.canvasNode, true)
			} else if t := h.ds.layoutTree(); t != nil && !h.canvasVisible(t) {
				// Canvas stayed focused while scrolled out of view (auto-paused):
				// bring it back into view so stepAndPaint does not pause it right back.
				h.ds.scrollIntoViewIfNeeded(h.canvasNode)
			}
		}
		h.press()
		return true
	case "Escape", "p", "P":
		if h.g.State == deeprun.StatePlaying {
			h.pause()
			return true
		}
		if h.g.State == deeprun.StatePaused && (k.Key == "p" || k.Key == "P") {
			if h.canvasNode != nil {
				if t := h.ds.layoutTree(); t != nil && !h.canvasVisible(t) {
					h.ds.scrollIntoViewIfNeeded(h.canvasNode)
				}
			}
			h.press()
			return true
		}
	}
	return false
}

// IsDeepRunPlay reports whether n is the Deep run play button of the
// current document (used by tui to enter its local interactive game mode).
func (d *Doc) IsDeepRunPlay(n *dom.Node) bool {
	if d == nil || d.ds == nil || d.ds.game == nil || n == nil {
		return false
	}
	return n.Type == dom.ElementNode && n.GetAttr("data-deeprun") == "play"
}

// RefreshDeepRunBest reloads the stored best score into the current
// document's Deep run display (called by tui after exiting interactive play).
func (d *Doc) RefreshDeepRunBest() {
	if d == nil || d.ds == nil || d.ds.game == nil {
		return
	}
	h := d.ds.game
	best := LoadDeepRunBest(d.ds.p.cfg.Profile)
	if best > h.g.Best {
		h.g.Best = best
		h.lastBest = best
	}
	h.paintNow()
	h.syncDOM()
}

// ---- Localized UI strings and markup ----

func deepRunScoreSummary(score, best int, showScore bool) string {
	switch {
	case showScore && best > 0:
		return i18n.T("deeprun.score_and_best", "{score} m · Best: {best} m", "score", score, "best", best)
	case showScore:
		return i18n.T("deeprun.score_only", "{score} m", "score", score)
	case best > 0:
		return i18n.T("deeprun.best_only", "Best: {best} m", "best", best)
	default:
		return ""
	}
}

func deepRunStatusText(st deeprun.State, score, best int) string {
	switch st {
	case deeprun.StateReady:
		return i18n.T("deeprun.ready", "Press Space or tap to swim")
	case deeprun.StatePlaying:
		return ""
	case deeprun.StatePaused:
		return i18n.T("deeprun.paused", "Paused — press Space to resume")
	case deeprun.StateGameOver:
		if best > 0 {
			return i18n.T("deeprun.gameover_best", "Game over · {score} m (Best: {best} m) · Press Space to swim again", "score", score, "best", best)
		}
		return i18n.T("deeprun.gameover", "Game over · {score} m · Press Space to swim again", "score", score)
	}
	return ""
}

func deepRunButtonText(st deeprun.State, textMode bool) string {
	if textMode {
		return i18n.T("deeprun.play_text", "Play Deep run")
	}
	switch st {
	case deeprun.StatePlaying:
		return i18n.T("deeprun.swim", "Swim up")
	case deeprun.StatePaused:
		return i18n.T("deeprun.resume", "Resume")
	case deeprun.StateGameOver:
		return i18n.T("deeprun.again", "Swim again")
	default:
		return i18n.T("deeprun.start", "Start swimming")
	}
}

// deepRunSectionHTML renders the accessible, script-free Deep run section
// embedded on about:ombrine and on offline network error pages.
func deepRunSectionHTML(textMode bool, best int, onErrorPage bool) string {
	title := html.EscapeString(i18n.T("deeprun.title", "Deep run"))
	help := html.EscapeString(i18n.T("deeprun.controls", "One-button swimmer game. Press Space, Up arrow, or tap to rise; avoid hooks, nets and jellyfish, and catch bubbles for bonus metres."))
	canvasLabel := html.EscapeString(i18n.T("deeprun.game_label", "Deep run game. Press Space or Up arrow to swim up."))
	status := html.EscapeString(deepRunStatusText(deeprun.StateReady, 0, best))
	btn := html.EscapeString(deepRunButtonText(deeprun.StateReady, textMode))
	score := html.EscapeString(deepRunScoreSummary(0, best, false))

	var b strings.Builder
	b.WriteString(`<section id="` + deepRunSectionID + `" class="deeprun`)
	if textMode {
		b.WriteString(` text-mode`)
	}
	b.WriteString(`" aria-labelledby="deeprun-title">`)
	b.WriteString(`<div class="deeprun-head"><h2 id="deeprun-title">`)
	b.WriteString(title)
	b.WriteString(`</h2><span id="` + deepRunScoreID + `" class="deeprun-score">`)
	b.WriteString(score)
	b.WriteString(`</span></div>`)
	if onErrorPage {
		skip := html.EscapeString(i18n.T("deeprun.skip_to_error", "Back to error message and Try again"))
		b.WriteString(`<p class="deeprun-skip-wrap"><a id="deeprun-skip" class="deeprun-skip" href="#neterr-top">`)
		b.WriteString(skip)
		b.WriteString(`</a></p>`)
	}
	b.WriteString(`<p id="deeprun-help" class="deeprun-help">`)
	b.WriteString(help)
	b.WriteString(`</p>`)

	if textMode {
		b.WriteString(`<div class="deeprun-bar"><button type="button" id="` + deepRunPlayID + `" class="deeprun-btn" data-deeprun="play">`)
		b.WriteString(btn)
		b.WriteString(`</button></div>`)
		preview := deeprun.New(deepRunDefaultSeed, best)
		var ag deeprun.ASCIIGrid
		deeprun.RenderASCII(preview, &ag)
		asciiLabel := html.EscapeString(i18n.T("deeprun.ascii_label", "Deep run ASCII ocean"))
		b.WriteString(`<pre id="` + deepRunASCIIID + `" class="deeprun-ascii" role="img" aria-label="`)
		b.WriteString(asciiLabel)
		b.WriteString(`">`)
		b.WriteString(html.EscapeString(ag.String()))
		b.WriteString(`</pre>`)
		b.WriteString(`<div id="` + deepRunStatusID + `" class="deeprun-status" role="status" aria-live="polite">`)
		b.WriteString(status)
		b.WriteString(`</div></section>`)
		return b.String()
	}

	b.WriteString(`<div class="deeprun-stage">`)
	b.WriteString(`<canvas id="` + deepRunCanvasID + `" width="` + strconv.Itoa(deeprun.CanvasW) + `" height="` + strconv.Itoa(deeprun.CanvasH) + `" tabindex="0" role="application" aria-label="`)
	b.WriteString(canvasLabel)
	b.WriteString(`" aria-describedby="deeprun-help"></canvas>`)
	b.WriteString(`<div id="` + deepRunStatusID + `" class="deeprun-status" role="status" aria-live="polite">`)
	b.WriteString(status)
	b.WriteString(`</div></div>`)
	b.WriteString(`<div class="deeprun-bar"><button type="button" id="` + deepRunPlayID + `" class="deeprun-btn" data-deeprun="play">`)
	b.WriteString(btn)
	b.WriteString(`</button></div></section>`)
	return b.String()
}

const deepRunCSS = `
.deeprun{margin:20px auto 0;padding:18px 20px;background:#fff;border:1px solid #dadce0;border-radius:12px;text-align:left;box-sizing:border-box;max-width:100%}
.deeprun-head{display:flex;align-items:baseline;justify-content:space-between;gap:12px;flex-wrap:wrap;margin:0 0 6px}
.deeprun-head h2{margin:0;font-size:17px;color:#102B40}
.deeprun-score{font-size:13px;font-weight:bold;color:#1c6b6e}
.deeprun-skip-wrap{margin:0 0 8px;font-size:13px}
.deeprun-skip{color:#1a73e8;text-decoration:none}
.deeprun-skip:hover,.deeprun-skip:focus{text-decoration:underline}
.deeprun-help{margin:0 0 12px;font-size:13px;line-height:1.45;color:#5f6368}
.deeprun-stage{position:relative;max-width:480px;margin:0 auto;border-radius:8px;overflow:hidden;background:#102B40;box-shadow:0 4px 14px rgba(16,43,64,.22)}
.deeprun-stage canvas{display:block;width:100%;height:auto;cursor:pointer;outline:none;touch-action:manipulation}
.deeprun-stage canvas:focus-visible{outline:2px solid #FFB577;outline-offset:-2px}
.deeprun-status{margin:8px 0 0;font-size:13px;font-weight:bold;color:#102B40;text-align:center;min-height:1.4em}
.deeprun-stage .deeprun-status{position:absolute;left:10px;right:10px;bottom:10px;margin:0;padding:6px 10px;border-radius:6px;background:rgba(16,43,64,.82);color:#e8faf6;font-size:13px;pointer-events:none}
.deeprun-stage .deeprun-status.playing{opacity:0;padding:0;background:transparent}
.deeprun-bar{display:flex;justify-content:center;gap:10px;flex-wrap:wrap;margin-top:12px}
.deeprun-btn{font:inherit;font-size:14px;font-weight:bold;padding:7px 18px;border:0;border-radius:6px;background:#102B40;color:#85E6D0;cursor:pointer;touch-action:manipulation}
.deeprun-btn:hover{background:#183d59}
.deeprun-btn:focus{outline:2px solid #FFB577;outline-offset:2px}
.deeprun-ascii{font-family:monospace;line-height:1.2;margin:8px 0;padding:8px;background:#102B40;color:#85E6D0;border-radius:6px;overflow-x:auto}
.deeprun.text-mode{margin:8px auto 0;padding:8px 12px}
.deeprun.text-mode .deeprun-bar{margin:6px 0}
.deeprun.text-mode .deeprun-ascii{margin:4px 0;padding:2px 4px}
@media (prefers-color-scheme: dark){
:root .deeprun{background:#292a2d;border-color:#3c4043}
:root .deeprun-head h2{color:#85E6D0}
:root .deeprun-score{color:#FFB577}
:root .deeprun-skip{color:#8ab4f8}
:root .deeprun-help{color:#bdc1c6}
:root .deeprun-status{color:#e8eaed}
:root .deeprun-btn{background:#85E6D0;color:#102B40}
:root .deeprun-btn:hover{background:#a5efe0}
}
`
