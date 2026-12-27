package ui

import (
	"time"

	"browser/engine"
	"browser/internal/buildinfo"
	"browser/internal/updates"
	"browser/profile"
)

// releaseVersion returns the running build's version string (overridden in tests).
var releaseVersion = func() string { return buildinfo.Build().Version }

func (b *Browser) releaseTick() {
	now := time.Now()
	if now.Before(b.releaseNext) {
		return
	}
	b.releaseNext = now.Add(time.Second)
	p := b.prof
	// Private windows (linked, standalone or always-private) must never
	// schedule update checks or write update state to any profile.
	if p == nil || p.Private() || b.cfg.Private || b.privateWindow() || b.cfg.AgentStdio != nil || b.cfg.ProfileInUse != "" {
		return
	}
	if !updates.ValidVersion(releaseVersion()) || !p.Persistent() || p.Remote() || engine.FirstRunNetworkHeld(p) || !profile.Weekly(p.Prefs()) {
		return
	}
	if b.sbar == nil && !b.fullscreen && !b.curPrivate() {
		if v := p.TakeNotice(); v != "" {
			b.showSessionBar(sessionBarUpdate, profile.SessionState{}, nil)
			b.sbar.version = v
		}
	}
	if now.Before(b.releasePoll) {
		return
	}
	b.releasePoll = now.Add(time.Hour)
	p.CheckRelease(b.loader, true)
}
