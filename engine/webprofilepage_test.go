package engine

import (
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"browser/dom"
	htmlp "browser/html"
	"browser/profile/webstore"
)

type fakeWebProfileHost struct {
	state           WebProfileState
	createErr       error
	unlockErr       error
	syncErr         error
	lockErr         error
	createCalls     int
	unlockCalls     int
	takeoverCalls   int
	tempCalls       int
	syncCalls       int
	lockCalls       int
	lastPass        string
	lastDeviceLabel string
}

func (f *fakeWebProfileHost) State() WebProfileState   { return f.state }
func (f *fakeWebProfileHost) Refresh() WebProfileState { return f.state }

func (f *fakeWebProfileHost) Create(pass, dev string) error {
	f.createCalls++
	f.lastPass = pass
	f.lastDeviceLabel = dev
	if f.createErr != nil {
		return f.createErr
	}
	f.state.Initialized = true
	f.state.Unlocked = true
	f.state.Seq = 1
	f.state.SyncState = "synced"
	return nil
}

func (f *fakeWebProfileHost) Unlock(pass, dev string, force bool) error {
	f.unlockCalls++
	if force {
		f.takeoverCalls++
	}
	f.lastPass = pass
	f.lastDeviceLabel = dev
	if f.unlockErr != nil {
		return f.unlockErr
	}
	f.state.Unlocked = true
	f.state.LeaseHeld = false
	f.state.SyncState = "synced"
	return nil
}

func (f *fakeWebProfileHost) ContinueTemporary() { f.tempCalls++ }
func (f *fakeWebProfileHost) SyncNow() error     { f.syncCalls++; return f.syncErr }
func (f *fakeWebProfileHost) Lock() error {
	f.lockCalls++
	if f.lockErr != nil {
		return f.lockErr
	}
	f.state.Unlocked = false
	return nil
}

func TestWebProfilePageDisabledByDefault(t *testing.T) {
	t.Parallel()
	tp := newTestPage(t, false)
	tp.load("about:webprofile")
	var text string
	tp.do(func(d *Doc) { text = d.Document().Body().TextContent() })
	if !strings.Contains(text, "Encrypted remote profiles are not enabled") {
		t.Fatalf("unexpected default page text: %q", text)
	}
}

func TestWebProfilePageSetupUnlockLeaseAndLock(t *testing.T) {
	t.Parallel()
	host := &fakeWebProfileHost{
		state: WebProfileState{
			Available:   true,
			Initialized: false,
			SecureHTTP:  false,
			QuotaBytes:  128 << 20,
		},
	}
	tp := newTestPage(t, false, func(c *Config) { c.WebProfile = host })
	tp.load("about:webprofile")

	var text string
	tp.do(func(d *Doc) { text = d.Document().Body().TextContent() })
	if !strings.Contains(text, "Plain HTTP connection") || !strings.Contains(text, "No password recovery") {
		t.Fatalf("setup page missing warnings: %q", text)
	}
	if !strings.Contains(text, "-client-ca") || !strings.Contains(text, "-cert") || !strings.Contains(text, "-key") {
		t.Fatal("missing TLS setup guidance")
	}

	// GET query parameters must NEVER trigger actions.
	tp.load("about:webprofile?op=create&passphrase=secret-canary-pass&confirm=secret-canary-pass")
	if host.createCalls != 0 {
		t.Fatalf("GET query triggered Create (%d calls)", host.createCalls)
	}

	// Mismatched passphrases must fail without calling Create and must NOT echo passphrase.
	ipAct(tp, formWith("op", "create"), map[string]string{
		"passphrase": "my-secret-passphrase-1",
		"confirm":    "different-passphrase-2",
		"device":     "iPad",
	}, "op=create")
	if host.createCalls != 0 {
		t.Fatalf("mismatched passphrases called Create")
	}
	var htmlOut string
	tp.do(func(d *Doc) {
		text = d.Document().Body().TextContent()
		htmlOut = htmlp.Serialize(d.Document().DocumentElement())
	})
	if !strings.Contains(text, "do not match") {
		t.Fatalf("expected mismatch error, got %q", text)
	}
	if strings.Contains(htmlOut, "my-secret-passphrase-1") || strings.Contains(htmlOut, "different-passphrase-2") {
		t.Fatal("rendered HTML echoed submitted passphrase!")
	}

	// Valid Create succeeds.
	ipAct(tp, formWith("op", "create"), map[string]string{
		"passphrase": "correct-horse-battery",
		"confirm":    "correct-horse-battery",
		"device":     "iPad Safari",
	}, "op=create")
	if host.createCalls != 1 || host.lastPass != "correct-horse-battery" || host.lastDeviceLabel != "iPad Safari" {
		t.Fatalf("Create args mismatch: calls=%d dev=%q", host.createCalls, host.lastDeviceLabel)
	}

	// Unlocked view shows revision, Sync now, and guarded Lock profile.
	tp.do(func(d *Doc) { text = d.Document().Body().TextContent() })
	if !strings.Contains(text, "Encrypted profile active") || !strings.Contains(text, "#1") {
		t.Fatalf("unlocked view missing status/revision: %q", text)
	}
	ipAct(tp, formWith("op", "sync"), nil, "op=sync")
	if host.syncCalls != 1 {
		t.Fatalf("syncCalls = %d, want 1", host.syncCalls)
	}
	ipAct(tp, formWith("op", "lock"), nil, "op=lock")
	if host.lockCalls != 1 {
		t.Fatalf("lockCalls = %d, want 1", host.lockCalls)
	}

	// Unlock flow with lease conflict and HTML-injection attempt in device label.
	host.state.Initialized = true
	host.state.Unlocked = false
	host.unlockErr = &webstore.LeaseHeldError{
		DeviceLabel: "<script>alert(1)</script>Other iPad",
		ExpiresAt:   time.Now().Add(45 * time.Second),
	}
	tp.load("about:webprofile")
	ipAct(tp, formWith("op", "unlock"), map[string]string{
		"passphrase": "correct-horse-battery",
	}, "op=unlock")
	tp.do(func(d *Doc) {
		text = d.Document().Body().TextContent()
		htmlOut = htmlp.Serialize(d.Document().DocumentElement())
	})
	if !strings.Contains(text, "Take over this profile") {
		t.Fatalf("lease conflict did not reveal takeover button: %q", text)
	}
	// Verify no <script> element was injected into the DOM.
	hasScript := false
	tp.do(func(d *Doc) {
		d.Document().Walk(func(n *dom.Node) bool {
			if n.IsHTMLElement("script") {
				hasScript = true
			}
			return !hasScript
		})
	})
	if hasScript || strings.Contains(htmlOut, "<script>alert(1)</script>") {
		t.Fatalf("unescaped HTML in device label: hasScript=%v html=%s", hasScript, htmlOut)
	}

	// Guarded takeover passes forceTakeover=true.
	host.unlockErr = nil
	ipAct(tp, formWith("op", "takeover"), map[string]string{
		"passphrase": "correct-horse-battery",
	}, "op=takeover")
	if host.takeoverCalls != 1 || !host.state.Unlocked {
		t.Fatalf("takeoverCalls=%d unlocked=%v", host.takeoverCalls, host.state.Unlocked)
	}
}

func TestWebProfileBlockedFromWebContent(t *testing.T) {
	t.Parallel()
	webInit, _ := url.Parse("https://evil.example/")
	wpURL, _ := url.Parse("about:webprofile")
	if err := navigationAllowed(webInit, wpURL, true); !errors.Is(err, errBlockedInternal) {
		t.Fatalf("web navigation to about:webprofile = %v, want errBlockedInternal", err)
	}
	intInit, _ := url.Parse("about:settings")
	if err := navigationAllowed(intInit, wpURL, true); err != nil {
		t.Fatalf("internal navigation to about:webprofile = %v, want nil", err)
	}
}

func TestWebProfileRemoteSettings(t *testing.T) {
	t.Parallel()
	body := string(execAbout("s-profile", map[string]any{"Private": true, "Remote": true}))
	if strings.Contains(body, "Private window") || !strings.Contains(body, "encrypted remote profile") {
		t.Fatal(body)
	}
}
