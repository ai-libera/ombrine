package engine

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"browser/a11y"
	"browser/internal/deeprun"
	"browser/internal/i18n"
	"browser/netload"
	"browser/platform"
	"browser/profile"
	"browser/textgrid"
)

// TestDeepRunAboutOmbrineGUI verifies Deep run on about:ombrine in GUI
// mode: script-free opaque origin, accessible application role and
// controls description, no autostart (0 wakeups while idle), Space to
// start/pause, and a valid rendered screenshot.
func TestDeepRunAboutOmbrineGUI(t *testing.T) {
	setTestLanguage(t, i18n.English)
	tp := newTestPage(t, false)
	tp.load("about:ombrine")

	var hasScript, scripting, opaque, isNullWin, hasGame bool
	var role, ariaLabel, describedBy, statusText string
	var state deeprun.State
	var wakeOK bool
	tp.do(func(d *Doc) {
		doc := d.Document()
		hasScript = len(doc.GetElementsByTagName("script")) > 0
		scripting = d.ds.scripting
		opaque = d.ds.opaque
		_, isNullWin = d.ds.win.(nullWindow)
		if d.ds.game != nil {
			hasGame = true
			state = d.ds.game.g.State
			_, wakeOK = d.ds.game.nextWake(time.Now())
		}
		if c := doc.GetElementByID(deepRunCanvasID); c != nil {
			role = c.GetAttr("role")
			ariaLabel = c.GetAttr("aria-label")
			describedBy = c.GetAttr("aria-describedby")
		}
		if st := doc.GetElementByID(deepRunStatusID); st != nil {
			statusText = st.TextContent()
		}
	})

	if hasScript || scripting || !opaque || !isNullWin {
		t.Fatalf("internal page invariants violated: script=%v scripting=%v opaque=%v nullWin=%v",
			hasScript, scripting, opaque, isNullWin)
	}
	if !hasGame {
		t.Fatal("about:ombrine did not attach Deep run host")
	}
	if state != deeprun.StateReady || wakeOK {
		t.Fatalf("initial game state=%v wakeOK=%v, want StateReady and no wakeup", state, wakeOK)
	}
	if role != "application" || !strings.Contains(ariaLabel, "Deep run") || describedBy != "deeprun-help" {
		t.Fatalf("canvas a11y wrong: role=%q label=%q describedby=%q", role, ariaLabel, describedBy)
	}
	if !strings.Contains(statusText, "Space") {
		t.Errorf("initial status %q lacks start instruction", statusText)
	}

	// Coexistence with about:ombrine's <audio id="croak">: Deep run must not
	// steal Space/Up keys when the audio element is focused.
	tp.do(func(d *Doc) {
		if croak := d.Document().GetElementByID("croak"); croak != nil {
			if d.ds.game.onKey(croak, platform.KeyEvent{Key: " ", Code: "Space", Down: true}) {
				t.Error("Deep run stole Space key from focused <audio id=\"croak\">")
			}
		}
	})

	// Smoke screenshot before start.
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	shot, err := tp.Screenshot(ctx)
	if err != nil || shot == nil || shot.Bounds().Empty() {
		t.Fatalf("Screenshot: %v", err)
	}

	// Space starts the game and advances ticks.
	tp.SendInput(platform.KeyEvent{Key: " ", Code: "Space", Down: true})
	tp.SendInput(platform.KeyEvent{Key: " ", Code: "Space", Down: false})
	tp.waitFor("deep run ticking", func(d *Doc) bool {
		return d.ds.game != nil && d.ds.game.g.State == deeprun.StatePlaying && d.ds.game.ticks >= 2
	})

	// Escape pauses the game and stops wakeups.
	tp.SendInput(platform.KeyEvent{Key: "Escape", Code: "Escape", Down: true})
	tp.SendInput(platform.KeyEvent{Key: "Escape", Code: "Escape", Down: false})
	tp.waitFor("deep run paused", func(d *Doc) bool {
		return d.ds.game != nil && d.ds.game.g.State == deeprun.StatePaused
	})
	tp.do(func(d *Doc) {
		if _, ok := d.ds.game.nextWake(time.Now()); ok {
			t.Error("paused game still requests event-loop wakeups")
		}
	})
}

// TestDeepRunZeroCPUWhenHidden verifies that hiding the tab pauses Deep
// run immediately and stops all ticks/wakeups (0 CPU while hidden).
func TestDeepRunZeroCPUWhenHidden(t *testing.T) {
	setTestLanguage(t, i18n.English)
	tp := newTestPage(t, false)
	tp.load("about:ombrine")

	// Start playing.
	tp.SendInput(platform.KeyEvent{Key: " ", Code: "Space", Down: true})
	tp.SendInput(platform.KeyEvent{Key: " ", Code: "Space", Down: false})
	tp.waitFor("playing", func(d *Doc) bool {
		return d.ds.game != nil && d.ds.game.g.State == deeprun.StatePlaying && d.ds.game.ticks >= 2
	})

	// Hide the tab -> must pause immediately and stop waking.
	tp.SetVisible(false)
	tp.waitFor("hidden paused", func(d *Doc) bool {
		return d.ds.game != nil && d.ds.game.g.State == deeprun.StatePaused
	})

	var ticksAtHide uint64
	var wakeOK, dueNow bool
	tp.do(func(d *Doc) {
		ticksAtHide = d.ds.game.ticks
		_, wakeOK = d.ds.game.nextWake(time.Now())
		dueNow = d.ds.game.due(time.Now())
	})
	if wakeOK || dueNow {
		t.Fatalf("hidden game still active: wakeOK=%v dueNow=%v", wakeOK, dueNow)
	}

	// Wait > 7 frame intervals and confirm zero ticks occurred.
	time.Sleep(120 * time.Millisecond)
	var ticksAfter uint64
	tp.do(func(d *Doc) { ticksAfter = d.ds.game.ticks })
	if ticksAfter != ticksAtHide {
		t.Fatalf("game ticked while hidden: before=%d after=%d", ticksAtHide, ticksAfter)
	}

	// Showing the tab keeps it paused (no ambush) until the user presses Space.
	tp.SetVisible(true)
	var stateAfterShow deeprun.State
	tp.do(func(d *Doc) { stateAfterShow = d.ds.game.g.State })
	if stateAfterShow != deeprun.StatePaused {
		t.Fatalf("state after SetVisible(true) = %v, want StatePaused", stateAfterShow)
	}
}

// TestDeepRunErrorPageShowsErrorRetryAndGame verifies that an offline /
// connection-refused error page keeps its error message and Retry button
// visible alongside a Skip/Back link and playable Deep run game, while
// TLS and OOM error pages do not attach the game.
func TestDeepRunErrorPageShowsErrorRetryAndGame(t *testing.T) {
	setTestLanguage(t, i18n.English)

	dead, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadURL := "http://" + dead.Addr().String() + "/offline-test"
	dead.Close()

	tp := newTestPage(t, false)
	tp.load(deadURL)

	var title, retryHref, retryText, skipHref, skipText, docTxt string
	var hasGame, hasCanvas, hasScript bool
	tp.do(func(d *Doc) {
		doc := d.Document()
		title = doc.Title()
		docTxt = docText0(d)
		hasScript = len(doc.GetElementsByTagName("script")) > 0
		hasGame = d.ds.game != nil
		hasCanvas = doc.GetElementByID(deepRunCanvasID) != nil
		if r := doc.GetElementByID("neterr-retry"); r != nil {
			retryHref = r.GetAttr("href")
			retryText = r.TextContent()
		}
		if s := doc.GetElementByID("deeprun-skip"); s != nil {
			skipHref = s.GetAttr("href")
			skipText = s.TextContent()
		}
	})

	if hasScript {
		t.Fatal("offline error page has <script>")
	}
	if title != "Unable to connect" {
		t.Errorf("title = %q, want Unable to connect", title)
	}
	if !strings.Contains(docTxt, deadURL) {
		t.Errorf("error page missing failed URL %q", deadURL)
	}
	if retryHref != deadURL || retryText != "Try again" {
		t.Errorf("retry link wrong: href=%q text=%q", retryHref, retryText)
	}
	if skipHref != "#neterr-top" || skipText == "" {
		t.Errorf("skip link wrong: href=%q text=%q", skipHref, skipText)
	}
	if !hasGame || !hasCanvas {
		t.Fatalf("offline error page missing Deep run: hasGame=%v hasCanvas=%v", hasGame, hasCanvas)
	}

	// Verify Retry link sits above the game section in layout (never hidden).
	var retryY, gameY float64
	tp.do(func(d *Doc) {
		lt := d.Layout()
		if lt == nil {
			return
		}
		if b, ok := lt.BorderBox(d.Document().GetElementByID("neterr-retry")); ok {
			retryY = b.Min.Y
		}
		if b, ok := lt.BorderBox(d.Document().GetElementByID(deepRunSectionID)); ok {
			gameY = b.Min.Y
		}
	})
	if !(retryY > 0 && gameY > retryY) {
		t.Errorf("layout order wrong: retryY=%.1f gameY=%.1f (retry must appear above game)", retryY, gameY)
	}

	// Non-offline errors (TLS, OOM, redirects) must NOT offer Deep run.
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"DNS", &net.DNSError{Err: "no such host", Name: "nope.test", IsNotFound: true}, true},
		{"DialOp", &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("network is unreachable")}, true},
		{"Timeout", netload.ErrTimeout, true},
		{"TLS", fmt.Errorf("tls: %w", x509.UnknownAuthorityError{}), false},
		{"Revocation", fmt.Errorf("netload: %w", &netload.RevocationListError{Subject: "revoked.test", IsCA: true}), false},
		{"OOM", ErrOutOfMemory, false},
		{"Redirects", netload.ErrTooManyRedirects, false},
	} {
		if got := isOfflineNetError(tc.err); got != tc.want {
			t.Errorf("isOfflineNetError(%s) = %v, want %v", tc.name, got, tc.want)
		}
	}

	// An iframe that fails with an offline error must NOT attach Deep run.
	framePage := loadPage(t, `<iframe id="f" src="`+deadURL+`"></iframe>`)
	var iframeCount int
	var iframeHasGame bool
	framePage.do(func(d *Doc) {
		for _, child := range d.ds.frames {
			if child != nil {
				iframeCount++
				if child.game != nil {
					iframeHasGame = true
				}
			}
		}
	})
	if iframeCount == 0 {
		t.Fatal("expected child iframe document")
	}
	if iframeHasGame {
		t.Fatal("offline iframe error page attached Deep run")
	}

	// Regular web content must never spoof Doc.IsDeepRunPlay via data-deeprun="play".
	webPage := loadPage(t, `<button id="spoof" data-deeprun="play">Play</button>`)
	var spoofPlay bool
	webPage.do(func(d *Doc) {
		spoofPlay = d.IsDeepRunPlay(d.Document().GetElementByID("spoof"))
	})
	if spoofPlay {
		t.Fatal("web page button spoofed Doc.IsDeepRunPlay")
	}
}

// TestDeepRunReducedMotionNoAutostart checks that reduced motion still
// offers the game but never starts animating automatically.
func TestDeepRunReducedMotionNoAutostart(t *testing.T) {
	setTestLanguage(t, i18n.English)
	tp := newTestPage(t, false, func(c *Config) {
		c.MediaPrefs = MediaPrefs{ReducedMotion: true}
	})
	tp.load("about:ombrine")

	time.Sleep(60 * time.Millisecond)
	var state deeprun.State
	var reduced bool
	var ticks uint64
	tp.do(func(d *Doc) {
		if d.ds.game == nil {
			t.Fatal("reduced motion hid Deep run")
		}
		state = d.ds.game.g.State
		reduced = d.ds.game.g.ReducedMotion
		ticks = d.ds.game.ticks
	})
	if state != deeprun.StateReady || !reduced || ticks != 0 {
		t.Fatalf("reduced motion state=%v reduced=%v ticks=%d, want StateReady, true, 0", state, reduced, ticks)
	}
}

// TestDeepRunBestScorePersistenceAndPrivate checks local profile prefs
// persistence, survival across site-data clearing, and no saving in
// private windows.
func TestDeepRunBestScorePersistenceAndPrivate(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	prof, err := profile.Open(profile.Options{Dir: dir, CacheBytes: -1})
	if err != nil {
		t.Fatal(err)
	}
	if got := LoadDeepRunBest(prof); got != 0 {
		t.Fatalf("fresh profile best = %d, want 0", got)
	}
	SaveDeepRunBest(prof, 145)
	SaveDeepRunBest(prof, 90) // lower score must not overwrite best
	if got := LoadDeepRunBest(prof); got != 145 {
		t.Fatalf("best after save = %d, want 145", got)
	}
	// Clearing site privacy state must keep the browser pref best score.
	clearPrivacyState(prof)
	if got := LoadDeepRunBest(prof); got != 145 {
		t.Fatalf("best after clearPrivacyState = %d, want 145", got)
	}
	if err := prof.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen from disk and confirm persistence.
	prof2, err := profile.Open(profile.Options{Dir: dir, CacheBytes: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer prof2.Close()
	if got := LoadDeepRunBest(prof2); got != 145 {
		t.Fatalf("reopened profile best = %d, want 145", got)
	}

	// Private profile never persists best score.
	priv := profile.OpenPrivate(profile.DefaultPrefs(), nil)
	SaveDeepRunBest(priv, 300)
	if got := LoadDeepRunBest(priv); got != 0 {
		t.Fatalf("private profile best = %d, want 0", got)
	}
	if raw := priv.Prefs().Extra(deepRunPrefsKey); len(raw) != 0 {
		t.Fatalf("private profile wrote prefs extra: %s", string(raw))
	}
}

// TestDeepRunTextModeRender verifies ASCII text-mode rendering of Deep
// run on about:ombrine and on an offline error page.
func TestDeepRunTextModeRender(t *testing.T) {
	setTestLanguage(t, i18n.English)
	tp := newTestPage(t, false, func(c *Config) {
		c.Width = int(80 * textgrid.CellW)
		c.Height = 600
		c.Fonts = TextFonts()
		c.TextMode = true
	})
	tp.load("about:ombrine")

	var out string
	var hasPlayBtn bool
	tp.do(func(d *Doc) {
		if g := d.TextGrid(); g != nil {
			out = g.Dump(textgrid.DumpOptions{})
		}
		hasPlayBtn = d.IsDeepRunPlay(d.Document().GetElementByID(deepRunPlayID))
	})
	if !strings.Contains(out, "><(((º>") {
		t.Errorf("text-mode Deep run lacks ASCII fish ><(((º>:\n%s", out)
	}
	if !strings.Contains(out, "Deep run") || !strings.Contains(out, "Play Deep run") {
		t.Errorf("text-mode Deep run lacks title or Play button:\n%s", out)
	}
	if !hasPlayBtn {
		t.Error("IsDeepRunPlay returned false for #deeprun-play")
	}
}

// TestDeepRunA11yAndTouch verifies assistive-technology DoDefault
// activation on #deeprun-canvas, live-region retention while playing,
// touchstart scroll passthrough when idle vs immediate swim without
// pan/zoom during active play, and credential-URL retry omission.
func TestDeepRunA11yAndTouch(t *testing.T) {
	setTestLanguage(t, i18n.English)
	tp := newTestPage(t, false, func(c *Config) {
		c.Width, c.Height = 800, 1000
		c.MaxTouchPoints = 5
	})
	hub := a11y.NewHub()
	hub.SetActive(true)
	m := hub.NewTree()
	tp.SetAccessibility(m)
	defer tp.SetAccessibility(nil)
	tp.load("about:ombrine")

	// Wait for the application canvas node in the a11y tree.
	var canvas a11y.Node
	a11yWait(t, "Deep run canvas node", func() bool {
		n, ok := findNode(m, func(n *a11y.Node) bool {
			return n.Role == a11y.RoleApplication && strings.Contains(n.Name, "Deep run")
		})
		if ok {
			canvas = n
		}
		return ok
	})

	// Touchstart while StateReady must NOT block scrolling (allows pan/zoom).
	var cx, cy int
	tp.do(func(d *Doc) {
		b, ok := d.Layout().BorderBox(d.Document().GetElementByID(deepRunCanvasID))
		if !ok {
			t.Fatal("missing canvas border box")
		}
		cx = int((b.Min.X + b.Max.X) / 2)
		cy = int((b.Min.Y + b.Max.Y) / 2)
	})
	ackReady := tp.touch(tev(platform.TouchStart, 0, tpt(1, float64(cx), float64(cy))), false)
	tp.touch(tev(platform.TouchEnd, 0, tpt(1, float64(cx), float64(cy))), false)
	if ackReady.Prevented || ackReady.Allow == 0 {
		t.Fatalf("touchstart in StateReady blocked scrolling: ack=%+v", ackReady)
	}

	// Assistive-technology DoDefault on #deeprun-canvas starts the game.
	if !m.Do(a11y.Action{Kind: a11y.DoDefault, Node: canvas.ID}) {
		t.Fatal("a11y DoDefault on Deep run canvas returned false")
	}
	tp.waitFor("a11y DoDefault started game", func(d *Doc) bool {
		return d.ds.game != nil && d.ds.game.g.State == deeprun.StatePlaying
	})

	// While playing, touchstart on #deeprun-canvas swims immediately and
	// prevents pan/zoom so rapid taps never scroll the page.
	tp.do(func(d *Doc) { d.ds.game.g.FishVY = 120 })
	ackPlay := tp.touch(tev(platform.TouchStart, 0, tpt(2, float64(cx), float64(cy))), false)
	var vyAfterTouch float64
	tp.do(func(d *Doc) { vyAfterTouch = d.ds.game.g.FishVY })
	tp.touch(tev(platform.TouchEnd, 0, tpt(2, float64(cx), float64(cy))), false)
	if !ackPlay.Prevented || ackPlay.Allow != 0 {
		t.Fatalf("touchstart in StatePlaying did not claim gesture: ack=%+v", ackPlay)
	}
	if vyAfterTouch >= 0 {
		t.Fatalf("FishVY after active touchstart = %.1f, want < 0 (upward swim)", vyAfterTouch)
	}

	// Status live region remains mounted in the a11y tree while playing.
	a11yWait(t, "status live region while playing", func() bool {
		_, ok := findNode(m, func(n *a11y.Node) bool { return n.Role == a11y.RoleStatus })
		return ok
	})

	// Error page retry link must omit URLs carrying userinfo credentials.
	credHTML := netErrorPageHTMLWith("http://user:secret@127.0.0.1:1/x", netload.ErrTimeout, false, 0, true)
	if strings.Contains(credHTML, `id="neterr-retry"`) || strings.Contains(credHTML, `href="http://user:`) {
		t.Errorf("netErrorPageHTMLWith emitted retry link with credentials")
	}
}

// TestDeepRunI18n verifies English, French, Spanish, German and Japanese
// translations of Deep run on about:ombrine.
func TestDeepRunI18n(t *testing.T) {
	cases := []struct {
		lang      i18n.Lang
		wantTitle string
		wantReady string
	}{
		{i18n.English, "Deep run", "Press Space or tap to swim"},
		{i18n.French, "Plongée", "Appuyez sur Espace ou touchez pour nager"},
		{i18n.Spanish, "Inmersión", "Pulsa Espacio o toca para nadar"},
		{i18n.German, "Tiefenlauf", "Leertaste drücken oder tippen zum Schwimmen"},
		{i18n.Japanese, "ディープラン", "Space キーを押すかタップして泳ぎます"},
	}
	for _, tc := range cases {
		setTestLanguage(t, tc.lang)
		tp := newTestPage(t, false)
		tp.load("about:ombrine")
		txt := docText(tp)
		if !strings.Contains(txt, tc.wantTitle) {
			t.Errorf("%s: missing title %q in:\n%s", tc.lang, tc.wantTitle, txt)
		}
		if !strings.Contains(txt, tc.wantReady) {
			t.Errorf("%s: missing ready prompt %q in:\n%s", tc.lang, tc.wantReady, txt)
		}
	}
}

// TestDeepRunShiftSpaceAndFocusScrollBounce verifies that Shift+Space is not
// intercepted by Deep run (preserving page-up scrolling) and that pressing
// Space while #deeprun-canvas is focused but scrolled out of view brings the
// canvas back into the viewport instead of bouncing Playing -> Paused.
func TestDeepRunShiftSpaceAndFocusScrollBounce(t *testing.T) {
	setTestLanguage(t, i18n.English)
	tp := newTestPage(t, false, func(c *Config) {
		c.Width, c.Height = 800, 320
	})
	tp.load("about:ombrine")

	// Shift+Space must not be intercepted by Deep run.
	tp.do(func(d *Doc) {
		c := d.Document().GetElementByID(deepRunCanvasID)
		if c == nil {
			t.Fatal("missing #deeprun-canvas")
		}
		if d.ds.game.onKey(c, platform.KeyEvent{Key: " ", Code: "Space", Down: true, Mods: platform.ModShift}) {
			t.Error("Deep run intercepted Shift+Space")
		}
		if d.ds.game.g.State != deeprun.StateReady {
			t.Errorf("state after Shift+Space = %v, want StateReady", d.ds.game.g.State)
		}
	})

	// Press Space to focus #deeprun-canvas, scroll it into view, and start playing.
	tp.SendInput(platform.KeyEvent{Key: " ", Code: "Space", Down: true})
	tp.SendInput(platform.KeyEvent{Key: " ", Code: "Space", Down: false})
	tp.waitFor("playing", func(d *Doc) bool {
		return d.ds.game != nil && d.ds.game.g.State == deeprun.StatePlaying && d.ds.game.ticks >= 2
	})

	// Scroll to the top of the page so #deeprun-canvas leaves the 320 px viewport
	// while remaining focused -> stepAndPaint must auto-pause the game.
	tp.do(func(d *Doc) {
		d.ds.scrollTo(0, 0)
		if d.ds.game.canvasVisible(d.ds.layoutTree()) {
			t.Fatal("expected #deeprun-canvas to be off-screen at scrollY=0 in 320px viewport")
		}
	})
	tp.waitFor("auto-paused off-screen", func(d *Doc) bool {
		return d.ds.game != nil && d.ds.game.g.State == deeprun.StatePaused
	})

	var focusedBefore bool
	tp.do(func(d *Doc) {
		focusedBefore = d.Document().Focused() == d.ds.game.canvasNode
	})
	if !focusedBefore {
		t.Fatal("expected #deeprun-canvas to remain focused after scrolling off-screen")
	}

	// Pressing Space again must scroll #deeprun-canvas back into view and keep
	// playing across subsequent ticks (no Playing -> Paused bounce).
	var ticksBefore uint64
	tp.do(func(d *Doc) { ticksBefore = d.ds.game.ticks })
	tp.SendInput(platform.KeyEvent{Key: " ", Code: "Space", Down: true})
	tp.SendInput(platform.KeyEvent{Key: " ", Code: "Space", Down: false})
	tp.waitFor("resumed and ticking visibly", func(d *Doc) bool {
		return d.ds.game != nil && d.ds.game.g.State == deeprun.StatePlaying && d.ds.game.ticks >= ticksBefore+3
	})
	tp.do(func(d *Doc) {
		if !d.ds.game.canvasVisible(d.ds.layoutTree()) {
			t.Error("#deeprun-canvas still off-screen after Space resume")
		}
	})
}
