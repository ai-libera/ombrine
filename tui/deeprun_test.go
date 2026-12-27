package tui

import (
	"image"
	"io"
	"strings"
	"testing"
	"time"

	"browser/internal/deeprun"
	"browser/internal/i18n"
	"browser/textgrid"
	"browser/tui/vt"
)

// TestTUIDeepRunPlay opens about:ombrine in the text browser, activates
// the Play Deep run button, swims with Space, pauses with P, and exits
// cleanly back to the page with Esc.
func TestTUIDeepRunPlay(t *testing.T) {
	r := startTUI(t, "about:ombrine", 80, 24)
	r.waitText("Argyrosomus regius")

	// Move selection past the header links (scrolling down past the Ombrine
	// card in an 80x24 terminal) to the Play Deep run button and activate it.
	for i := 0; i < 12; i++ {
		if strings.Contains(r.ft.emu.reversed(1, r.ft.rows-1), "Play Deep run") {
			break
		}
		r.ft.send(keyTab)
		time.Sleep(30 * time.Millisecond)
	}
	r.waitRev("Play Deep run")
	r.ft.send(keyEnter)

	// Interactive game box opens in Ready state (showing ASCII fish and controls).
	r.waitText("Space/Up: swim")
	r.waitText("><(((º>")

	// Press Space to start swimming.
	r.ft.send(" ")
	r.waitText("P: pause")

	// Let a few ticks elapse so distance advances.
	time.Sleep(220 * time.Millisecond)

	// Pause with P (stops ticker).
	r.ft.send("p")
	r.waitText("Paused")

	// Exit with Esc back to about:ombrine.
	r.ft.send(keyEsc)
	r.waitText("Play Deep run")
}

// TestTUIDeepRunFooterAndDefensiveModeGame verifies that every real locale's
// game footer fits in the minimal 50-cell box without truncating the Esc exit
// hint, that wide scores expand the footer strip on wider terminals, and that
// modeGame suppresses terminal image placements and closes cleanly on dialogs.
func TestTUIDeepRunFooterAndDefensiveModeGame(t *testing.T) {
	prevLang := i18n.Current()
	defer i18n.SetLanguage(prevLang)

	readRow := func(s *vt.Screen, cols, y int) string {
		var b strings.Builder
		for x := 0; x < cols; x++ {
			c := s.Get(x, y)
			if c.W == 0 {
				continue
			}
			r := c.R
			if r == 0 {
				r = ' '
			}
			b.WriteRune(r)
		}
		return b.String()
	}

	needW := deeprun.ASCIICols + 2
	needH := deeprun.ASCIIRows + 4
	states := []deeprun.State{
		deeprun.StateReady,
		deeprun.StatePlaying,
		deeprun.StatePaused,
		deeprun.StateGameOver,
	}

	for _, lang := range i18n.Languages {
		i18n.SetLanguage(lang)
		wantEsc := "Esc"
		if lang == i18n.French {
			wantEsc = "Échap"
		}
		scr := vt.NewScreen(io.Discard, needW, needH+2, vt.TrueColor)
		a := &app{
			scr:  scr,
			cols: needW,
			rows: needH + 2,
			mode: modeGame,
			game: &deepRunTUI{g: deeprun.New(1, 0)},
		}
		a.game.g.Distance = 999
		deeprun.RenderASCII(a.game.g, &a.game.grid)
		for _, st := range states {
			scr.Clear()
			a.game.g.State = st
			a.drawGame()
			// Footer sits on the last row of the centered game box.
			y0 := a.pageTop() + (a.pageRows()-needH)/2
			footerRow := readRow(scr, needW, y0+needH-1)
			if !strings.Contains(footerRow, wantEsc) {
				t.Errorf("lang=%s state=%v truncated exit hint %q in %q", lang, st, wantEsc, strings.TrimSpace(footerRow))
			}
		}
	}

	// Huge score on a wider 80-col terminal widens the footer strip instead of clipping Esc.
	i18n.SetLanguage(i18n.English)
	scr80 := vt.NewScreen(io.Discard, 80, 24, vt.TrueColor)
	a80 := &app{
		scr:  scr80,
		cols: 80,
		rows: 24,
		mode: modeGame,
		game: &deepRunTUI{g: deeprun.New(1, 0)},
	}
	a80.game.g.State = deeprun.StateGameOver
	a80.game.g.Distance = 123456789
	a80.drawGame()
	y0 := a80.pageTop() + (a80.pageRows()-needH)/2
	row := readRow(scr80, 80, y0+needH-1)
	if !strings.Contains(row, "Esc: back") {
		t.Errorf("wide terminal truncated footer: %q", strings.TrimSpace(row))
	}

	// Defensive modeGame handling: placements() suppresses terminal graphics.
	scr80.Clear()
	img := image.NewRGBA(image.Rect(0, 0, 10, 10))
	aImg := &app{
		scr:  scr80,
		cols: 80,
		rows: 24,
		mode: modeNormal,
		img:  imageState{proto: vt.ImageKitty, on: true},
		tabState: &tabState{
			grid: &textgrid.Grid{
				Images: []textgrid.Image{{Pix: img, Rect: textgrid.Rect{C0: 0, R0: 0, C1: 4, R1: 4}}},
			},
		},
	}
	if pl := aImg.placements(); len(pl) != 1 {
		t.Fatalf("placements() in modeNormal = %d, want 1", len(pl))
	}
	aImg.mode = modeGame
	if pl := aImg.placements(); len(pl) != 0 {
		t.Fatalf("placements() in modeGame = %d, want 0", len(pl))
	}

	// Defensive modeGame handling: showDialog stops the running game ticker cleanly.
	dt := &deepRunTUI{g: deeprun.New(1, 0)}
	dt.startTicker()
	aDlg := &app{
		mode: modeGame,
		game: dt,
	}
	aDlg.showDialog(&jsDialog{kind: "alert", msg: "hi"})
	if aDlg.mode != modeDialog {
		t.Fatalf("mode after showDialog = %v, want modeDialog", aDlg.mode)
	}
	if aDlg.game != nil {
		t.Fatal("showDialog left a.game non-nil")
	}
	if dt.ticker != nil {
		t.Fatal("showDialog left Deep run ticker running")
	}
}
