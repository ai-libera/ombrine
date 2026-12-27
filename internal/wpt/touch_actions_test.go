//go:build linux

package wpt

import (
	"context"
	"testing"
	"time"

	"browser/engine"
)

func TestTouchActions(t *testing.T) {
	s := &session{token: "test:", evals: map[string]chan string{}}
	s.p = engine.NewPage(engine.Config{Width: 400, Height: 300, DPR: 1, ScriptingEnabled: true, OnConsole: s.console})
	defer s.p.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s.p.Navigate("data:text/html,<body style=width:900px>touch")
	if err := s.p.WaitIdle(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.eval(ctx, `(window.events=[],["touchstart","touchmove","touchend"].forEach(k=>addEventListener(k,()=>events.push(k))))`); err != nil {
		t.Fatal(err)
	}
	msg := s.runActions([]tdSource{{Type: "pointer", Parameters: map[string]any{"pointerType": "touch"}, Actions: []tdAction{
		{Type: "pointerMove", X: 60, Y: 60}, {Type: "pointerDown"}, {Type: "pointerMove", X: 20, Y: 60}, {Type: "pointerUp"},
	}}})
	if msg != "" {
		t.Fatal(msg)
	}
	if err := s.p.WaitIdle(ctx); err != nil {
		t.Fatal(err)
	}
	if got, err := s.eval(ctx, "scrollX"); err != nil || got != "40" {
		t.Fatalf("scrollX %s, error %v", got, err)
	}
	if got, err := s.eval(ctx, "events"); err != nil || got != `["touchstart","touchmove","touchend"]` {
		t.Fatalf("events %s, error %v", got, err)
	}
}
