package profile

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"browser/internal/buildinfo"
	"browser/internal/updates"
	"browser/netload"
	"browser/platform/netcost"
)

const DefaultWeekly = true

func Weekly(ps *PrefStore) bool {
	if ps == nil {
		return false
	}
	v := ps.Extra("weeklyUpdates")
	if len(v) == 0 {
		return DefaultWeekly
	}
	return string(v) == "true"
}

// Releases returns the profile's update-check state. Private profiles keep
// their own isolated state and never touch the regular profile.
func (p *Profile) Releases() *ReleaseChecks {
	if p == nil {
		return nil
	}
	return &p.Root().releases
}

type ReleaseChecks struct {
	mu        sync.Mutex
	view      ReleaseView
	cancel    context.CancelFunc
	automatic bool
	pending   string
}

type ReleaseView struct {
	Revision                               uint64
	Manifest                               *updates.Manifest
	Busy, Failed, Show, Checked, ReadError bool
	Match                                  string
}

func (c *ReleaseChecks) View() ReleaseView {
	if c == nil {
		return ReleaseView{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	v := c.view
	if v.Manifest != nil && !v.Manifest.Fresh(time.Now()) {
		return ReleaseView{Revision: v.Revision + 1, Failed: true, Busy: v.Busy}
	}
	return v
}

func (c *ReleaseChecks) Cancel() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cancel != nil {
		c.cancel()
	}
}

func (p *Profile) SetWeekly(on bool) error {
	if p == nil || p.Prefs() == nil {
		return nil
	}
	raw, _ := json.Marshal(on)
	err := p.Prefs().SetExtra("weeklyUpdates", raw)
	c := p.Releases()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.view.Revision++
	if !on {
		c.pending = ""
		if c.automatic && c.cancel != nil {
			c.cancel()
		}
	}
	return err
}

func (c *ReleaseChecks) ToggleFiles() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.view.Show = !c.view.Show
	c.view.Revision++
}

type releaseRecord struct {
	Issued  uint64
	Digest  string `json:",omitempty"`
	Attempt int64
}

func record(ps *PrefStore) (r releaseRecord, ok bool) {
	b := ps.Extra("releaseRecord")
	if len(b) == 0 {
		return r, true
	}
	if json.Unmarshal(b, &r) != nil {
		return releaseRecord{}, false
	}
	if r.Digest != "" && (r.Issued == 0 || !updates.ValidDigest(r.Digest)) {
		return releaseRecord{}, false
	}
	return r, true
}

func (r releaseRecord) save(ps *PrefStore) error {
	raw, _ := json.Marshal(r)
	return ps.SetExtra("releaseRecord", raw)
}

// CheckRelease serializes all regular windows and containers on the root
// regular profile. Private profiles never check for updates or write state.
func (p *Profile) CheckRelease(l *netload.Loader, auto bool) {
	if p == nil || p.Private() || l == nil {
		return
	}
	p.checkRelease(auto, buildinfo.Build().Version, netcost.Metered, func(ctx context.Context, last uint64, lastDigest string) (*updates.Manifest, error) {
		return updates.Fetch(ctx, l, last, lastDigest)
	})
}

type releaseFetch func(context.Context, uint64, string) (*updates.Manifest, error)

func (p *Profile) checkRelease(auto bool, local string, metered func(context.Context) bool, fetch releaseFetch) {
	if p == nil || p.Private() {
		return
	}
	p = p.Root()
	ps, c := p.Prefs(), p.Releases()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cancel != nil {
		return
	}
	r, ok := record(ps)
	if !ok {
		c.view = ReleaseView{Revision: c.view.Revision + 1, Failed: true}
		return
	}
	if auto && (!Weekly(ps) || time.Now().Unix() < r.Attempt+7*86400) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	c.cancel, c.automatic = cancel, auto
	c.view.Busy = true
	c.view.Revision++
	go func() {
		defer cancel()
		var m *updates.Manifest
		skip := auto && (metered(ctx) || !Weekly(ps))
		if !skip && ctx.Err() == nil {
			r.Attempt = time.Now().Unix()
			if r.save(ps) == nil && ctx.Err() == nil {
				var err error
				m, err = fetch(ctx, r.Issued, r.Digest)
				if err == nil {
					r.Issued = m.Issued
					if m.Digest != "" {
						r.Digest = m.Digest
					}
					if r.save(ps) != nil {
						m = nil
					}
				}
			}
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		c.cancel = nil
		c.view.Busy = false
		c.view.Revision++
		if skip || ctx.Err() == context.Canceled && m == nil {
			return
		}
		c.view = ReleaseView{Revision: c.view.Revision, Manifest: m, Failed: m == nil}
		c.pending = ""
		if m != nil && auto && Weekly(ps) {
			if status, _ := m.Compare(local); status == updates.Security {
				c.pending = m.Latest
			}
		}
	}()
}

// TakeNotice claims a pending notice only when a regular window has space
// for it. Private profiles never claim or persist update notices.
func (p *Profile) TakeNotice() string {
	if p == nil || p.Private() {
		return ""
	}
	p = p.Root()
	c := p.Releases()
	c.mu.Lock()
	v := c.pending
	c.pending = ""
	if v == "" || c.view.Manifest == nil || !c.view.Manifest.Fresh(time.Now()) {
		c.mu.Unlock()
		return ""
	}
	c.mu.Unlock()
	ps := p.Prefs()
	raw, _ := json.Marshal(v)
	if !Weekly(ps) || string(ps.Extra("releaseNotice")) == string(raw) {
		return ""
	}
	_ = ps.SetExtra("releaseNotice", raw)
	return v
}

func (c *ReleaseChecks) VerifyFile(path string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	m := c.view.Manifest
	if m == nil || !m.Fresh(time.Now()) || c.cancel != nil || path == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	c.cancel, c.automatic = cancel, false
	c.view.Busy = true
	c.view.Checked = false
	c.view.Revision++
	go func() {
		defer cancel()
		name, err := m.Match(ctx, path)
		c.mu.Lock()
		defer c.mu.Unlock()
		c.cancel = nil
		c.view.Busy = false
		c.view.Revision++
		c.view.Checked = ctx.Err() != context.Canceled
		c.view.Match, c.view.ReadError = name, err != nil
	}()
}
