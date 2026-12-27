package ui

import (
	"encoding/json"
	"net/url"
	"slices"
	"sync"

	"browser/engine"
	"browser/profile"
)

// Leave room for indentation when the prefs file is saved.
const maxLeaveSites = 200

func leaveSites(p *profile.Profile) []string {
	var sites []string
	if p == nil || json.Unmarshal(p.PermissionPrefs().Extra("clearOnLeave"), &sites) != nil || len(sites) > maxLeaveSites {
		return nil
	}
	return sites
}

func (b *Browser) leaveProfile(t *tab) *profile.Profile {
	if t == nil {
		return nil
	}
	p := b.tabProfile(t)
	// tabProfile falls back to the window after a private session or container ends.
	if (t.priv || t.ctr.id != "") && p == b.prof {
		return nil
	}
	return p
}

func (b *Browser) clearOnLeave(t *tab, site string) bool {
	return site != "" && slices.Contains(leaveSites(b.leaveProfile(t)), site)
}

// Serialize read-modify-write across windows sharing a permission store.
var leavePrefsMu sync.Mutex

func (b *Browser) setClearOnLeave(t *tab, site string, clear bool) {
	p := b.leaveProfile(t)
	if p == nil || site == "" || len(site) > 255 || profile.NormalizeSite(site) != site {
		return
	}
	leavePrefsMu.Lock()
	defer leavePrefsMu.Unlock()
	sites := leaveSites(p)
	if slices.Contains(sites, site) == clear {
		return
	}
	if clear {
		if len(sites) >= maxLeaveSites {
			return
		}
		sites = append(sites, site)
	} else {
		sites = slices.DeleteFunc(sites, func(s string) bool { return s == site })
	}
	var raw []byte
	if len(sites) > 0 {
		raw, _ = json.Marshal(sites)
	}
	_ = p.PermissionPrefs().SetExtra("clearOnLeave", raw)
}

type siteVisit struct {
	prof *profile.Profile
	site string
}

// Track committed documents across window goroutines. A tab keeps its
// visit when moved or discarded. Counts have one entry at most per tab.
type siteVisits struct {
	mu     sync.Mutex
	counts map[siteVisit]int
}

func (v *siteVisits) commit(t *tab, gen uint64, p *profile.Profile, raw string) {
	u, err := url.Parse(raw)
	if err != nil {
		u = nil
	}
	v.change(t, gen, siteVisit{p, profile.SiteKey(u)})
}

func (v *siteVisits) close(t *tab) {
	v.change(t, t.x.pageGen.Add(1), siteVisit{})
}

func (v *siteVisits) change(t *tab, gen uint64, next siteVisit) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if gen != t.x.pageGen.Load() {
		return
	}
	prev := t.visit
	if prev == next {
		return
	}
	t.visit = next
	if next.prof != nil && next.site != "" {
		if v.counts == nil {
			v.counts = make(map[siteVisit]int)
		}
		v.counts[next]++
	}
	if prev.prof == nil || prev.site == "" {
		return
	}
	v.counts[prev]--
	if v.counts[prev] == 0 {
		delete(v.counts, prev)
		if slices.Contains(leaveSites(prev.prof), prev.site) {
			prev.prof.ClearSite(prev.site)
			engine.SiteDataCleared()
		}
	}
}
