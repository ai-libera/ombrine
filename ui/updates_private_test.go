package ui

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"browser/netload"
	"browser/profile"
)

func TestPrivateWindowsNeverCheckUpdates(t *testing.T) {
	oldVer := releaseVersion
	releaseVersion = func() string { return "0.3.0" }
	defer func() { releaseVersion = oldVer }()

	log := &hostLog{}
	netload.SetDialOverride(func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			host = addr
		}
		log.add(host)
		return nil, errors.New("test: no network")
	})
	defer netload.SetDialOverride(nil)
	st := netload.NewNetworkState(false)
	st.SetResolver(log)
	old := netload.DefaultNetworkState()
	netload.SetDefaultNetworkState(st)
	defer netload.SetDefaultNetworkState(old)

	// 1. Always-private startup on a persistent regular profile with weekly checks due.
	reg, _ := alwaysPrivateProfile(t, true)
	defer reg.Close()
	if !profile.Weekly(reg.Prefs()) {
		t.Fatal("expected weekly checks enabled by default")
	}
	h := startTabs(t, Config{Profile: reg, Home: "about:blank"}, true)
	h.on(func() {
		if !h.b.prof.Private() {
			t.Fatal("expected always-private window")
		}
		h.b.releaseNext = time.Time{}
		h.b.releasePoll = time.Time{}
		h.b.releaseTick()
	})
	time.Sleep(150 * time.Millisecond)
	if got := reg.Prefs().Extra("releaseRecord"); len(got) != 0 {
		t.Fatalf("always-private window wrote releaseRecord to regular profile: %s", got)
	}
	if reg.Releases().View().Revision != 0 {
		t.Fatal("always-private window mutated regular Releases view")
	}
	for _, host := range log.list() {
		if releaseHost(host) {
			t.Fatalf("always-private window contacted release host %q", host)
		}
	}

	// 2. Linked private window opened from a regular persistent profile.
	// Hold the regular parent window's own tick so only the linked private
	// window's releaseTick runs during this assertion.
	releaseVersion = func() string { return "" }
	reg2, _ := alwaysPrivateProfile(t, false)
	defer reg2.Close()
	h2 := startTabs(t, Config{Profile: reg2, Home: "about:blank"}, true)
	var pw *Browser
	h2.on(func() {
		h2.b.releaseNext = time.Now().Add(time.Hour)
		h2.b.releasePoll = time.Now().Add(time.Hour)
		var err error
		pw, err = h2.b.openPrivateWindow()
		if err != nil {
			t.Errorf("openPrivateWindow: %v", err)
		}
	})
	if pw == nil {
		pw = newWindowOf(t, h2.b, h2.b)
	}
	releaseVersion = func() string { return "0.3.0" }
	tabsOnUI(t, pw, func() {
		if !pw.prof.Private() || pw.prof.RegularProfile() != reg2 {
			t.Fatal("expected linked private window")
		}
		pw.releaseNext = time.Time{}
		pw.releasePoll = time.Time{}
		pw.releaseTick()
	})
	time.Sleep(150 * time.Millisecond)
	if got := reg2.Prefs().Extra("releaseRecord"); len(got) != 0 {
		t.Fatalf("linked private window wrote releaseRecord to regular profile: %s", got)
	}
	if reg2.Releases().View().Revision != 0 {
		t.Fatal("linked private window mutated regular Releases view")
	}
	for _, host := range log.list() {
		if releaseHost(host) {
			t.Fatalf("linked private window contacted release host %q", host)
		}
	}

	// 3. Standalone -private window.
	standalone := profile.OpenPrivate(profile.DefaultPrefs(), nil)
	defer standalone.Close()
	h3 := startTabs(t, Config{Profile: standalone, Private: true, Home: "about:blank"}, true)
	h3.on(func() {
		h3.b.releaseNext = time.Time{}
		h3.b.releasePoll = time.Time{}
		h3.b.releaseTick()
	})
	time.Sleep(150 * time.Millisecond)
	if got := standalone.Prefs().Extra("releaseRecord"); len(got) != 0 {
		t.Fatalf("standalone private window wrote releaseRecord: %s", got)
	}
	for _, host := range log.list() {
		if releaseHost(host) {
			t.Fatalf("standalone private window contacted release host %q", host)
		}
	}
}
