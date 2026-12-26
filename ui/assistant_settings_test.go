package ui

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"browser/engine"
	"browser/profile"
)

// TestAssistSettingsUploadRejectsProfileDir verifies that the AI assistant
// settings page refuses to set the active custom profile directory (or a
// subdirectory of it, where assistant-keys.bin and passwords.vault live)
// as the upload folder, matching agent settings (ui/agent_prefs.go).
func TestAssistSettingsUploadRejectsProfileDir(t *testing.T) {
	profDir := filepath.Join(t.TempDir(), "custom-profile")
	p, err := profile.Open(profile.Options{Dir: profDir, CacheBytes: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	x := assistAppFor(nil, p)
	x.mu.Lock()
	x.opened = true
	x.mu.Unlock()
	close(x.keysCh)
	defer releaseAssistApp(nil, p)

	subDir := filepath.Join(profDir, "sub")
	if err := os.MkdirAll(subDir, 0o700); err != nil {
		t.Fatal(err)
	}
	safeDir := filepath.Join(t.TempDir(), "uploads")
	if err := os.MkdirAll(safeDir, 0o700); err != nil {
		t.Fatal(err)
	}

	c := &engine.SettingsContext{Profile: p, Prefs: p.Prefs()}
	for _, bad := range []string{profDir, subDir} {
		msg := assistSettingsAction(c, url.Values{"op": {"uploads"}, "uploaddir": {bad}})
		if msg == "" {
			t.Errorf("assistSettingsAction accepted protected dir %q", bad)
		}
		if got := readAssistSettings(p.Prefs()).UploadDir; got != "" {
			t.Errorf("protected dir %q was saved as UploadDir=%q", bad, got)
		}
	}

	msg := assistSettingsAction(c, url.Values{"op": {"uploads"}, "uploaddir": {safeDir}})
	if msg != "" {
		t.Errorf("assistSettingsAction rejected safe dir %q: %q", safeDir, msg)
	}
	if got := readAssistSettings(p.Prefs()).UploadDir; got != safeDir {
		t.Errorf("UploadDir = %q, want %q", got, safeDir)
	}
}
