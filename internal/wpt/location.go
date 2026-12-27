//go:build linux

package wpt

import (
	"context"
	"sync"
	"time"

	"browser/engine"
	"browser/platform/location"
	"browser/profile"
)

type geoCommand struct {
	State string
	Fix   *location.Fix
	Error bool
}

// Each test gets an isolated store and synthetic coordinates. The runner
// never calls a system provider or opens a browser permission prompt.
type geoDriver struct {
	mu      sync.Mutex
	profile *profile.Profile
	current geoCommand
}

func (s *session) installLocation(cfg *engine.Config) {
	g := &geoDriver{profile: profile.OpenInMemory()}
	cfg.Profile = g.profile
	cfg.Location = g
	cfg.OnPermissionRequest = func(_ engine.PermissionRequest, decide func(engine.PermissionDecision)) {
		decide(engine.PermissionDecision{})
	}
	s.geo = g
}

func (g *geoDriver) command(s *session, c geoCommand) string {
	if c.State == "" {
		g.mu.Lock()
		g.current = c
		g.mu.Unlock()
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var u string
	if !s.p.Do(ctx, func(d *engine.Doc) { u = d.URL() }) {
		return "missing test document"
	}
	v := map[string]profile.Toggle{"granted": profile.ToggleAllow, "denied": profile.ToggleBlock}[c.State]
	if err := engine.SetLocationPermission(g.profile.PermissionPrefs(), u, v, true); err != nil {
		return err.Error()
	}
	return ""
}

func (g *geoDriver) StartLocation(_, _ bool, report func(location.Fix, int)) func() {
	g.mu.Lock()
	c := g.current
	g.mu.Unlock()
	if c.Fix != nil {
		f := *c.Fix
		f.Timestamp = time.Now().UnixMilli()
		report(f, 0)
	} else if c.Error {
		report(location.Fix{}, 2)
	}
	return func() {}
}
