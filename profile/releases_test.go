package profile

import (
	"context"
	"strings"
	"testing"
	"time"

	"browser/internal/updates"
	"browser/netload"
)

func TestReleaseRecord(t *testing.T) {
	dir := t.TempDir()
	open := func() *Profile {
		p, err := Open(Options{Dir: dir, CacheBytes: -1})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	exp := time.Now().UTC().AddDate(0, 0, 20).Format(time.DateOnly)
	digest43 := strings.Repeat("a", 64)
	p := open()
	if !Weekly(p.Prefs()) {
		t.Fatal("weekly default")
	}
	r := releaseRecord{Issued: 42, Attempt: time.Now().Unix()}
	if err := r.save(p.Prefs()); err != nil {
		t.Fatal(err)
	}
	p.CheckRelease(&netload.Loader{}, true)
	if p.Releases().View().Revision != 0 {
		t.Fatal("early check")
	}
	offer := func(p *Profile, wantDigest string) string {
		r.Attempt = 0
		if prev, _ := record(p.Prefs()); prev.Issued > r.Issued {
			r.Issued = prev.Issued
			r.Digest = prev.Digest
		}
		if err := r.save(p.Prefs()); err != nil {
			t.Fatal(err)
		}
		fetch := func(ctx context.Context, last uint64, lastDigest string) (*updates.Manifest, error) {
			if last != r.Issued || lastDigest != wantDigest {
				t.Errorf("last=(%d,%q) want (%d,%q)", last, lastDigest, r.Issued, wantDigest)
			}
			return &updates.Manifest{Latest: "1.2.3", Minimum: "1.2.3", Issued: 43, Expires: exp, Digest: digest43}, nil
		}
		wait := func() {
			limit := time.Now().Add(5 * time.Second)
			for p.Releases().View().Busy {
				if time.Now().After(limit) {
					t.Fatal("check timed out")
				}
				time.Sleep(time.Millisecond)
			}
		}
		p.checkRelease(true, "1.2.2", func(context.Context) bool { return true }, fetch)
		wait()
		if p.Releases().View().Manifest != nil {
			t.Fatal("metered check")
		}
		p.checkRelease(true, "1.2.2", func(context.Context) bool { return false }, fetch)
		wait()
		if p.Releases().View().Manifest == nil {
			t.Fatal("automatic check failed")
		}
		return p.TakeNotice()
	}
	if offer(p, "") != "1.2.3" || p.TakeNotice() != "" {
		t.Fatal("notice")
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	p = open()
	if got, ok := record(p.Prefs()); !ok || got.Issued != 43 || got.Digest != digest43 || got.Attempt == 0 {
		t.Fatal(got)
	}
	if offer(p, digest43) != "" {
		t.Fatal("notice repeated after restart")
	}
	// Corrupt digest in releaseRecord must fail closed.
	if err := p.Prefs().SetExtra("releaseRecord", []byte(`{"Issued":43,"Digest":"bad","Attempt":0}`)); err != nil {
		t.Fatal(err)
	}
	if _, ok := record(p.Prefs()); ok {
		t.Fatal("corrupt digest accepted")
	}
	if err := p.SetWeekly(false); err != nil {
		t.Fatal(err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	p = open()
	defer p.Close()
	if Weekly(p.Prefs()) {
		t.Fatal("forgot opt out")
	}
}

func TestPrivateProfileNeverChecks(t *testing.T) {
	reg, err := Open(Options{Dir: t.TempDir(), CacheBytes: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer reg.Close()

	linked := OpenPrivate(reg.Prefs().Get(), reg.Prefs().Sites())
	linked.LinkRegular(reg)
	defer linked.Close()

	standalone := OpenPrivate(DefaultPrefs(), nil)
	defer standalone.Close()

	calls := 0
	exp := time.Now().UTC().AddDate(0, 0, 20).Format(time.DateOnly)
	fetch := func(ctx context.Context, last uint64, lastDigest string) (*updates.Manifest, error) {
		calls++
		return &updates.Manifest{Latest: "1.2.3", Minimum: "1.2.3", Issued: 10, Expires: exp, Digest: strings.Repeat("a", 64)}, nil
	}

	for name, p := range map[string]*Profile{"linked": linked, "standalone": standalone} {
		for _, auto := range []bool{true, false} {
			p.checkRelease(auto, "1.0.0", func(context.Context) bool { return false }, fetch)
			limit := time.Now().Add(2 * time.Second)
			for (p.Releases().View().Busy || reg.Releases().View().Busy) && time.Now().Before(limit) {
				time.Sleep(time.Millisecond)
			}
			if calls != 0 {
				t.Fatalf("%s private profile (auto=%v) called fetch %d times", name, auto, calls)
			}
			if got := reg.Prefs().Extra("releaseRecord"); len(got) != 0 {
				t.Fatalf("%s private profile wrote releaseRecord to regular profile: %s", name, got)
			}
			if got := p.Prefs().Extra("releaseRecord"); len(got) != 0 {
				t.Fatalf("%s private profile wrote releaseRecord: %s", name, got)
			}
			if reg.Releases().View().Revision != 0 {
				t.Fatalf("%s private profile mutated regular Releases view", name)
			}
			if p.Releases().View().Revision != 0 {
				t.Fatalf("%s private profile mutated own Releases view", name)
			}
		}
	}

	// Even if regular has a pending notice, a linked private profile must never claim or write it.
	reg.Releases().mu.Lock()
	reg.Releases().view.Manifest = &updates.Manifest{Latest: "1.2.3", Expires: exp}
	reg.Releases().pending = "1.2.3"
	reg.Releases().mu.Unlock()
	if v := linked.TakeNotice(); v != "" {
		t.Fatalf("linked private profile claimed notice %q", v)
	}
	if got := reg.Prefs().Extra("releaseNotice"); len(got) != 0 {
		t.Fatalf("linked private profile wrote releaseNotice to regular profile: %s", got)
	}
}
