package ui

import (
	"testing"

	"browser/platform"
)

type fontWindow struct {
	platform.Window
	factor float64
}

func (w *fontWindow) FontScale() float64 { return w.factor }

func TestMobileFontScale(t *testing.T) {
	w := &fontWindow{factor: 1.3}
	b := Browser{win: w, cfg: Config{Window: w, DPR: 2.625}, scale: 2.625}
	b.as = &b.asReg
	b.ph.on = true
	b.initA11yPrefs()
	if got := b.uiFontSize(); got != 19.5 {
		t.Errorf("startup text %v", got)
	}
	w.factor = 2
	b.handle(platform.ExposeEvent{})
	if got := b.uiFontSize(); got != 30 {
		t.Errorf("live text %v", got)
	}
	if b.scale != 2.625 || b.cfg.DPR != 2.625 {
		t.Error("font preference changed density")
	}
	b.ph.on = false
	w.factor = 3.118
	b.handle(platform.ExposeEvent{})
	if b.uiFontSize() != 13*1.35 || b.a11yp.media.FontScale != 3.118 {
		t.Errorf("tablet text %v, page preference %v", b.uiFontSize(), b.a11yp.media.FontScale)
	}
	b.ph.on = true
	w.factor = 1
	b.handle(platform.ExposeEvent{})
	if got := b.uiFontSize(); got != 15 {
		t.Errorf("default text %v", got)
	}
}
