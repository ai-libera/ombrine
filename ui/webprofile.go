package ui

import (
	"sync"

	"browser/internal/i18n"
)

// WebProfileNotice reports a non-blocking encrypted remote profile sync
// state change to the chrome infobar (sessionbar.go).
type WebProfileNotice struct {
	// State is "offline", "lease-lost", "conflict", "quota-exceeded",
	// or "" when sync recovers.
	State string
}

type webProfileUI struct {
	stop chan struct{}
	wg   sync.WaitGroup
}

func (b *Browser) initWebProfile() {
	if b.cfg.app != nil {
		return // primary window watches the channels
	}
	if b.cfg.WebProfileNotice == nil && b.cfg.WebProfileReopen == nil {
		return
	}
	b.wp.stop = make(chan struct{})
	b.wp.wg.Add(1)
	go func() {
		defer b.wp.wg.Done()
		noticeCh := b.cfg.WebProfileNotice
		reopenCh := b.cfg.WebProfileReopen
		for noticeCh != nil || reopenCh != nil {
			select {
			case <-b.wp.stop:
				return
			case n, ok := <-noticeCh:
				if !ok {
					noticeCh = nil
					continue
				}
				b.postUser(func() { b.applyWebProfileNotice(n) })
			case _, ok := <-reopenCh:
				if !ok {
					reopenCh = nil
					continue
				}
				b.postUser(func() {
					if b.app != nil {
						reopenApps.Store(b.app, true)
						b.app.quitAll()
					}
				})
				return
			}
		}
	}()
}

func (b *Browser) stopWebProfile() {
	if b.wp.stop == nil {
		return
	}
	close(b.wp.stop)
	b.wp.wg.Wait()
	b.wp.stop = nil
}

func (b *Browser) applyWebProfileNotice(n WebProfileNotice) {
	switch n.State {
	case "":
		if b.sbar != nil && b.sbar.kind == sessionBarWebProfile && (b.sbar.wpState == "offline" || b.sbar.wpState == "quota-exceeded") {
			b.hideSessionBar()
		}
	case "offline", "lease-lost", "conflict", "quota-exceeded":
		b.sbar = &sessionBar{kind: sessionBarWebProfile, wpState: n.State}
		b.updateChromeHeight()
		b.resizePage()
	}
}

func webProfileBarText(sb *sessionBar) (msg, button string) {
	switch sb.wpState {
	case "offline":
		if sb.busy {
			return i18n.T("webprofile.bar_retrying", "Reconnecting to profile server…"), i18n.T("webprofile.bar_retry", "Retry now")
		}
		return i18n.T("webprofile.bar_offline", "Profile server unreachable — changes are kept in memory and will sync when reconnected."), i18n.T("webprofile.bar_retry", "Retry now")
	case "lease-lost":
		return i18n.T("webprofile.bar_lease_lost", "Another device took over this profile — changes in this tab are not being saved."), i18n.T("webprofile.bar_status", "Profile status")
	case "conflict":
		return i18n.T("webprofile.bar_conflict", "This profile changed on the server while you were offline — open Profile status to review."), i18n.T("webprofile.bar_status", "Profile status")
	case "quota-exceeded":
		return i18n.T("webprofile.bar_quota", "Profile storage quota on the server is full — clear site data or raise -profile-quota."), i18n.T("webprofile.bar_status", "Profile status")
	default:
		return "", ""
	}
}

func (b *Browser) webProfileBarAction(name string) {
	sb := b.sbar
	if sb == nil {
		return
	}
	switch name {
	case "sessbarclose":
		b.hideSessionBar()
	case "sessbarbtn":
		if sb.wpState == "offline" && b.cfg.WebProfile != nil {
			if sb.busy {
				return
			}
			sb.busy = true
			b.dirtyCh = true
			host := b.cfg.WebProfile
			go func() {
				err := host.SyncNow()
				b.postUser(func() {
					if b.sbar == sb {
						sb.busy = false
						if err == nil {
							b.hideSessionBar()
						} else {
							b.dirtyCh = true
						}
					}
				})
			}()
			return
		}
		b.hideSessionBar()
		b.newTab("about:webprofile")
	}
}
