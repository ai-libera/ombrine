package ui

import (
	"browser/engine"
	"browser/internal/i18n"
	"browser/profile"
)

func (b *Browser) leaveItem(key string) popItem {
	t := b.pop.tab
	clear := b.clearOnLeave(t, key)
	return popItem{kind: itemToggle, id: "leave", label: i18n.T("sitecontrols.leave", "Clear site data on leaving"), on: clear, act: func() {
		b.setClearOnLeave(t, key, !clear)
	}}
}

func (b *Browser) localDeviceItem(key string) popItem {
	ps := b.permPrefs(b.pop.tab)
	block := engine.BlockLocalDevices(ps, key)
	return popItem{kind: itemToggle, id: "localdevices", label: i18n.T("sitecontrols.devices", "Block local network devices"), on: block, act: func() {
		_ = engine.SetBlockLocalDevices(ps, key, !block)
	}}
}

// Preserve the distinction between gesture-only (default) and explicit block.
func (b *Browser) popupChoice(ps *profile.PrefStore, key string) popItem {
	ss, _ := ps.Site(key)
	hint, next := i18n.T("common.default", "Default"), profile.ToggleBlock
	switch ss.Popups {
	case profile.ToggleBlock:
		hint, next = i18n.T("siteinfo.blocked", "Blocked"), profile.ToggleAllow
	case profile.ToggleAllow:
		hint, next = i18n.T("siteinfo.allowed", "Allowed"), profile.ToggleDefault
	}
	return popItem{kind: itemAction, id: "popups", label: i18n.T("settings.sites.popups", "Pop-ups"), hint: hint, act: func() {
		ps.UpdateSite(key, func(s *profile.SiteSettings) { s.Popups = next })
	}}
}

func (b *Browser) resetItem(id, label string, reset func()) popItem {
	return popItem{kind: itemAction, id: "reset-" + id, label: i18n.T("common.reset", "Reset") + " · " + label, act: func() {
		reset()
		b.closePopup()
	}}
}
