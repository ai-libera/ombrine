package tui

import (
	"crypto/rand"
	"encoding/binary"
	"time"

	"browser/engine"
	"browser/internal/deeprun"
	"browser/internal/i18n"
	"browser/tui/vt"
)

// Interactive ASCII Deep run mode (modeGame) for the text-mode browser.
//
// Updating a DOM <pre> through engine layout + textgrid on every tick
// would relayout the page and cross goroutines on every frame. Running
// internal/deeprun directly on the TUI's screen loop at a modest 12.5 Hz
// tick (80 ms) keeps redraws diff-only and cheap, and stops the ticker
// completely when ready, paused, game over, suspended, or closed (0 CPU).

const tuiGameTickInterval = 80 * time.Millisecond

var (
	colGameWater   = vt.RGB(0x10, 0x2B, 0x40) // ink #102B40
	colGameSurface = vt.RGB(0x4E, 0x8C, 0xB0)
	colGameBody    = vt.RGB(0x85, 0xE6, 0xD0) // sea-glass #85E6D0
	colGameTail    = vt.RGB(0xFF, 0xB5, 0x77) // copper #FFB577
	colGameHook    = vt.RGB(0xDB, 0xE6, 0xEE)
	colGameNet     = vt.RGB(0xC7, 0x9E, 0x6B)
	colGameJelly   = vt.RGB(0xE8, 0x9B, 0xD8)
	colGameBubble  = vt.RGB(0xC8, 0xFA, 0xEF)
)

type deepRunTUI struct {
	g          *deeprun.Game
	grid       deeprun.ASCIIGrid
	ticker     *time.Ticker
	lastStep   time.Time
	gameOverAt time.Time
	savedBest  int
}

func tuiDeepRunSeed() uint64 {
	var b [8]byte
	if _, err := rand.Read(b[:]); err == nil {
		if s := binary.LittleEndian.Uint64(b[:]); s != 0 {
			return s
		}
	}
	return 0x4f6d6272696e6501
}

func (a *app) startDeepRun() {
	best := engine.LoadDeepRunBest(a.prof)
	if a.game != nil {
		a.game.stopTicker()
	}
	g := deeprun.New(tuiDeepRunSeed(), best)
	dt := &deepRunTUI{
		g:         g,
		savedBest: best,
	}
	deeprun.RenderASCII(g, &dt.grid)
	a.game = dt
	a.mode = modeGame
}

// stopDeepRun stops the game ticker, persists any new best score, and
// clears a.game without contacting the engine loop (safe to call from
// showDialog while the engine loop may be blocked on a dialog reply).
func (a *app) stopDeepRun() bool {
	if a.game == nil {
		return false
	}
	a.game.stopTicker()
	if a.game.g.Best > a.game.savedBest {
		a.game.savedBest = a.game.g.Best
		engine.SaveDeepRunBest(a.prof, a.game.g.Best)
	}
	a.game = nil
	if a.mode == modeGame {
		a.mode = modeNormal
	}
	return true
}

func (a *app) closeDeepRun() {
	if !a.stopDeepRun() {
		return
	}
	if a.page != nil {
		a.do(func(d *engine.Doc) { d.RefreshDeepRunBest() })
	}
}

func (dt *deepRunTUI) startTicker() {
	if dt.ticker == nil {
		dt.ticker = time.NewTicker(tuiGameTickInterval)
		dt.lastStep = time.Now()
	}
}

func (dt *deepRunTUI) stopTicker() {
	if dt.ticker != nil {
		dt.ticker.Stop()
		dt.ticker = nil
	}
}

func (dt *deepRunTUI) pause() {
	if dt == nil {
		return
	}
	dt.g.Pause()
	dt.stopTicker()
	deeprun.RenderASCII(dt.g, &dt.grid)
}

func (a *app) gameTickC() <-chan time.Time {
	if a.mode != modeGame || a.game == nil || a.game.ticker == nil {
		return nil
	}
	return a.game.ticker.C
}

func (a *app) gameTick() {
	dt := a.game
	if a.mode != modeGame || dt == nil {
		return
	}
	if dt.g.State != deeprun.StatePlaying {
		dt.stopTicker()
		return
	}
	now := time.Now()
	sec := now.Sub(dt.lastStep).Seconds()
	dt.lastStep = now
	dt.g.Step(sec)
	deeprun.RenderASCII(dt.g, &dt.grid)
	if dt.g.State == deeprun.StateGameOver {
		dt.gameOverAt = now
		dt.stopTicker()
		if dt.g.Best > dt.savedBest {
			dt.savedBest = dt.g.Best
			engine.SaveDeepRunBest(a.prof, dt.g.Best)
		}
	}
}

func (a *app) gameEvent(ev vt.Event) {
	dt := a.game
	if dt == nil {
		a.mode = modeNormal
		return
	}
	if ev.Kind != vt.EvKey {
		return
	}
	if ev.Key == vt.KeyEscape {
		a.closeDeepRun()
		return
	}
	if ev.Key == vt.KeyRune && ev.Mod&vt.ModCtrl != 0 {
		switch ev.Rune {
		case 'c', 'q':
			a.closeDeepRun()
		case 'z':
			dt.pause()
			a.suspend()
		case 'l':
			a.scr.Invalidate()
		}
		return
	}
	switch {
	case ev.Key == vt.KeyUp || (ev.Key == vt.KeyRune && ev.Rune == ' '):
		now := time.Now()
		if dt.g.State == deeprun.StateGameOver && !dt.gameOverAt.IsZero() {
			dt.g.AdvanceGameOver(now.Sub(dt.gameOverAt).Seconds())
		}
		if dt.g.Press() {
			if dt.g.State == deeprun.StatePlaying {
				dt.startTicker()
			}
			deeprun.RenderASCII(dt.g, &dt.grid)
		}
	case ev.Key == vt.KeyRune && (ev.Rune == 'p' || ev.Rune == 'P'):
		if dt.g.State == deeprun.StatePlaying {
			dt.pause()
		} else if dt.g.State == deeprun.StatePaused {
			dt.g.Resume()
			dt.startTicker()
			deeprun.RenderASCII(dt.g, &dt.grid)
		}
	case ev.Key == vt.KeyRune && (ev.Rune == 'q' || ev.Rune == 'Q'):
		a.closeDeepRun()
	}
}

func (a *app) drawGame() {
	dt := a.game
	if dt == nil {
		return
	}
	s := a.scr
	needW := deeprun.ASCIICols + 2
	needH := deeprun.ASCIIRows + 4
	if a.cols < needW || a.pageRows() < needH {
		msg := i18n.T("tui.deeprun.small", "Terminal too small for Deep run (Esc: back)")
		s.Text(1, a.pageTop(), truncate(msg, max(1, a.cols-2)), colBarText, colBar, 0)
		return
	}

	x0 := (a.cols - needW) / 2
	y0 := a.pageTop() + (a.pageRows()-needH)/2
	if y0 < a.pageTop() {
		y0 = a.pageTop()
	}

	// Header row: title + score + best.
	title := i18n.T("deeprun.title", "Deep run")
	var scoreStr string
	if dt.g.Best > 0 {
		scoreStr = i18n.T("deeprun.score_and_best", "{score} m · Best: {best} m", "score", dt.g.Score(), "best", dt.g.Best)
	} else {
		scoreStr = i18n.T("deeprun.score_only", "{score} m", "score", dt.g.Score())
	}
	for x := 0; x < needW; x++ {
		s.Set(x0+x, y0, vt.Cell{R: ' ', W: 1, FG: colGameBody, BG: colGameWater, Attr: vt.AttrBold})
	}
	s.Text(x0+1, y0, title, colGameBody, colGameWater, vt.AttrBold)
	sw := textWidth(scoreStr)
	if x0+needW-1-sw > x0+1+textWidth(title) {
		s.Text(x0+needW-1-sw, y0, scoreStr, colGameTail, colGameWater, vt.AttrBold)
	}

	// Top border.
	s.Set(x0, y0+1, vt.Cell{R: '┌', W: 1, FG: colGameBody, BG: colGameWater})
	for x := 1; x < needW-1; x++ {
		s.Set(x0+x, y0+1, vt.Cell{R: '─', W: 1, FG: colGameBody, BG: colGameWater})
	}
	s.Set(x0+needW-1, y0+1, vt.Cell{R: '┐', W: 1, FG: colGameBody, BG: colGameWater})

	// Playfield rows.
	for r := 0; r < deeprun.ASCIIRows; r++ {
		ry := y0 + 2 + r
		s.Set(x0, ry, vt.Cell{R: '│', W: 1, FG: colGameBody, BG: colGameWater})
		for c := 0; c < deeprun.ASCIICols; c++ {
			ch := dt.grid.Cells[r][c]
			if ch == 0 {
				ch = ' '
			}
			fg := colGameBody
			attr := vt.Attr(0)
			switch dt.grid.Kinds[r][c] {
			case deeprun.CellSurface:
				fg = colGameSurface
			case deeprun.CellFishBody:
				fg = colGameBody
				attr = vt.AttrBold
			case deeprun.CellFishTail:
				fg = colGameTail
				attr = vt.AttrBold
			case deeprun.CellHook:
				fg = colGameHook
			case deeprun.CellNet:
				fg = colGameNet
			case deeprun.CellJelly:
				fg = colGameJelly
			case deeprun.CellBubble:
				fg = colGameBubble
			}
			s.Set(x0+1+c, ry, vt.Cell{R: ch, W: 1, FG: fg, BG: colGameWater, Attr: attr})
		}
		s.Set(x0+needW-1, ry, vt.Cell{R: '│', W: 1, FG: colGameBody, BG: colGameWater})
	}

	// Bottom border.
	by := y0 + 2 + deeprun.ASCIIRows
	s.Set(x0, by, vt.Cell{R: '└', W: 1, FG: colGameBody, BG: colGameWater})
	for x := 1; x < needW-1; x++ {
		s.Set(x0+x, by, vt.Cell{R: '─', W: 1, FG: colGameBody, BG: colGameWater})
	}
	s.Set(x0+needW-1, by, vt.Cell{R: '┘', W: 1, FG: colGameBody, BG: colGameWater})

	// Footer hint / state line.
	var footer string
	switch dt.g.State {
	case deeprun.StateReady:
		footer = i18n.T("tui.deeprun.ready", "Space/Up: swim · Esc: back")
	case deeprun.StatePlaying:
		footer = i18n.T("tui.deeprun.playing", "Space/Up: swim · P: pause · Esc: back")
	case deeprun.StatePaused:
		footer = i18n.T("tui.deeprun.paused", "Paused · Space/P: resume · Esc: back")
	case deeprun.StateGameOver:
		footer = i18n.T("tui.deeprun.gameover", "Game over ({score} m) · Space: again · Esc: back", "score", dt.g.Score())
	}
	// Widen the footer strip within the terminal when a long score or locale
	// string exceeds the 48-cell box so the Esc exit hint stays visible.
	fw := needW
	if tw := textWidth(footer) + 2; tw > fw {
		fw = min(tw, a.cols)
	}
	fx0 := (a.cols - fw) / 2
	for x := 0; x < fw; x++ {
		s.Set(fx0+x, by+1, vt.Cell{R: ' ', W: 1, FG: colBarText, BG: colBar})
	}
	s.Text(fx0+1, by+1, truncate(footer, fw-2), colBarText, colBar, 0)
}
