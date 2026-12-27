package ui

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"browser/profile"
)

func TestCTBrowsingWarning(t *testing.T) {
	testCTBar(t, true)
}

func TestCTBrowsingTransition(t *testing.T) {
	testCTBar(t, false)
}

func testCTBar(t *testing.T, expired bool) {
	dir := t.TempDir()
	stamp := time.Now().UTC().Add(-71 * 24 * time.Hour)
	if !expired {
		stamp = time.Now().UTC().Add(-69 * 24 * time.Hour)
	}
	var ops []any
	for _, name := range []string{"east", "west"} {
		k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		der, _ := x509.MarshalPKIXPublicKey(&k.PublicKey)
		id := sha256.Sum256(der)
		ops = append(ops, map[string]any{"name": name, "logs": []any{map[string]any{"key": der, "log_id": id[:], "state": map[string]any{"usable": map[string]any{"timestamp": stamp}}}}})
	}
	data, _ := json.Marshal(map[string]any{"operators": ops, "log_list_timestamp": stamp})
	record, _ := json.Marshal(map[string]any{"List": "https://example.test/list", "Data": data, "Updated": time.Now()})
	if err := os.WriteFile(filepath.Join(dir, "transparency.json"), record, 0600); err != nil {
		t.Fatal(err)
	}
	p, err := profile.Open(profile.Options{Dir: dir, CacheBytes: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if p.CTStatus().Stale != expired {
		t.Fatal("unexpected publication age")
	}
	win := newFancy(900, 600, 1)
	b, done := startMenuUI(t, Config{Window: win, Home: "about:blank", Profile: p, Quiet: true})
	defer quitUI(t, win, done)
	if !expired {
		onUI(t, b, func() {
			expiry := stamp.Add(70 * 24 * time.Hour)
			b.tickCT(expiry.Add(-time.Second))
			if b.sbar != nil {
				t.Error("early warning")
			}
			b.tickCT(expiry)
			if b.sbar == nil || b.sbar.kind != sessionBarCT {
				t.Error("missing warning at expiry")
			}
			b.sessionBarAction("sessbarclose")
			b.tickCT(expiry.Add(time.Minute))
			if b.sbar != nil {
				t.Error("repeated warning")
			}
		})
		return
	}
	waitUntil(t, "expired list warning", func() bool {
		var shown bool
		onUI(t, b, func() { shown = b.sbar != nil })
		return shown
	})
	onUI(t, b, func() {
		if b.sbar == nil || b.sbar.kind != sessionBarCT {
			t.Error("wrong bar")
			return
		}
		b.pop.url = "https://example.test/"
		b.pop.tab = b.cur()
		found := false
		for _, item := range b.siteInfoItems() {
			if item.id == "ct-paused" && item.label == ctPauseText() {
				found = true
			}
		}
		if !found {
			t.Error("missing site info warning")
		}
		b.sessionBarAction("sessbarbtn")
		b.tickCT(time.Now().Add(time.Minute))
		if b.sbar != nil {
			t.Error("warning still open")
		}
	})

	waitUntil(t, "CT settings", func() bool {
		var opened bool
		onUI(t, b, func() { opened = b.cur().url == "about:settings#ct" })
		return opened
	})
}
