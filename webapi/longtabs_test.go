package webapi_test

import (
	"testing"
	"time"
)

func TestLongHiddenTimers(t *testing.T) {
	e := throttleEnv(t)
	e.W.SetHidden(true)
	e.Advance(time.Hour)
	for i := 0; i < 60; i++ {
		e.Run("setTimeout(function(){rec()}, 10)")
		e.Advance(time.Second)
	}
	wakes := map[string]bool{}
	for _, r := range runsOf(e) {
		wakes[r] = true
	}
	t.Logf("wake-ups in minute=%d", len(wakes))
	if n := len(wakes); n > 2 || n == 0 {
		t.Errorf("expected minute batching, got %d", n)
	}
	e.W.SetHidden(false)
	e.Advance(time.Second)
	if n := len(runsOf(e)); n != 60 {
		t.Errorf("lost timers: %d", n)
	}
}
