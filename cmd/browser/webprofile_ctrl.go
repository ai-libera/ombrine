package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"browser/engine"
	"browser/profile"
	"browser/profile/webstore"
	"browser/ui"
)

const webProfileURL = "about:webprofile"

// webProfileController implements engine.WebProfileHost and coordinates
// creating, unlocking, syncing and locking an end-to-end encrypted
// remote profile with ui.Run's ErrReopenProfile loop.
type webProfileController struct {
	baseURL    string
	token      string
	secureHTTP bool
	origTarget string
	httpClient *http.Client
	iterations int // 0 => webstore.DefaultIterations

	noticeCh chan ui.WebProfileNotice
	reopenCh chan struct{}

	mu          sync.Mutex
	managedLoop bool
	activeProf  *profile.Profile
	store       *webstore.Store
	minSeq      uint64
	lastInspect *webstore.ServerStatus
	lastErr     string
	unlocked    bool

	pendingProf *profile.Profile
	pendingHome string
	hasPending  bool
}

var _ engine.WebProfileHost = (*webProfileController)(nil)

func newWebProfileController(baseURL, token string, secureHTTP bool, origTarget string, httpClient *http.Client) *webProfileController {
	return &webProfileController{
		baseURL:    strings.TrimRight(baseURL, "/"),
		token:      token,
		secureHTTP: secureHTTP,
		origTarget: origTarget,
		httpClient: httpClient,
		noticeCh:   make(chan ui.WebProfileNotice, 8),
		reopenCh:   make(chan struct{}, 1),
	}
}

// validateProfileEndpoint resolves rawEndpoint against pageOrigin and
// verifies it stays strictly same-origin under /profile/ without
// credentials, query parameters or fragments.
func validateProfileEndpoint(rawEndpoint, pageOrigin string) (baseURL string, secureHTTP bool, err error) {
	rawEndpoint = strings.TrimSpace(rawEndpoint)
	pageOrigin = strings.TrimSpace(pageOrigin)
	if rawEndpoint == "" || pageOrigin == "" {
		return "", false, errors.New("empty profile endpoint or origin")
	}
	orig, err := url.Parse(pageOrigin)
	if err != nil || orig.Host == "" || orig.User != nil || (orig.Scheme != "http" && orig.Scheme != "https") {
		return "", false, errors.New("invalid page origin")
	}
	u, err := orig.Parse(rawEndpoint)
	if err != nil {
		return "", false, err
	}
	if u.Scheme != orig.Scheme || !strings.EqualFold(u.Host, orig.Host) {
		return "", false, errors.New("profile endpoint must be same-origin")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", false, errors.New("profile endpoint must not include credentials, query or fragment")
	}
	if !strings.HasPrefix(u.Path, "/profile/") {
		return "", false, errors.New("profile endpoint path must start with /profile/")
	}
	secure := strings.EqualFold(u.Scheme, "https") || isLoopbackHostname(u.Hostname())
	return strings.TrimRight(u.String(), "/"), secure, nil
}

func isLoopbackHostname(host string) bool {
	h := strings.Trim(strings.ToLower(strings.TrimSuffix(host, ".")), "[]")
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func (c *webProfileController) NoticeChan() <-chan ui.WebProfileNotice { return c.noticeCh }
func (c *webProfileController) ReopenChan() <-chan struct{}            { return c.reopenCh }

func (c *webProfileController) SetManagedLoop(prof *profile.Profile) {
	c.mu.Lock()
	c.managedLoop = true
	c.activeProf = prof
	c.mu.Unlock()
}

func (c *webProfileController) Unlocked() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.unlocked
}

func (c *webProfileController) TakePending() (*profile.Profile, string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.hasPending {
		return nil, "", false
	}
	p, h := c.pendingProf, c.pendingHome
	c.pendingProf, c.pendingHome, c.hasPending = nil, "", false
	c.activeProf = p
	if !c.unlocked {
		for range len(c.noticeCh) {
			select {
			case <-c.noticeCh:
			default:
			}
		}
	}
	return p, h, true
}

func (c *webProfileController) FlushActive() {
	c.mu.Lock()
	prof := c.activeProf
	c.mu.Unlock()
	if prof != nil && prof.Remote() {
		_ = prof.Flush()
	}
}

func (c *webProfileController) State() engine.WebProfileState {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stateLocked()
}

func (c *webProfileController) stateLocked() engine.WebProfileState {
	st := engine.WebProfileState{
		Available:  true,
		Unlocked:   c.unlocked,
		SecureHTTP: c.secureHTTP,
		ServerErr:  c.lastErr,
	}
	if c.store != nil && c.unlocked {
		ws := c.store.Status()
		st.Initialized = true
		st.SyncState = ws.State.String()
		st.Seq = ws.Seq
		st.UpdatedAt = ws.UpdatedAt
		st.Pending = ws.Pending
		st.UsedBytes = ws.UsedBytes
		st.QuotaBytes = ws.QuotaBytes
		if ws.Err != nil {
			st.ServerErr = webstore.SanitizeDeviceLabel(ws.Err.Error())
		}
		return st
	}
	if c.lastInspect != nil {
		st.Initialized = c.lastInspect.Initialized
		st.Seq = c.lastInspect.Seq
		st.LeaseHeld = c.lastInspect.LeaseHeld
		st.LeaseDevice = c.lastInspect.DeviceLabel
		st.LeaseUntil = c.lastInspect.ExpiresAt
		st.UsedBytes = c.lastInspect.UsedBytes
		st.QuotaBytes = c.lastInspect.QuotaBytes
	}
	return st
}

func (c *webProfileController) Refresh() engine.WebProfileState {
	c.mu.Lock()
	unlocked := c.unlocked && c.store != nil
	c.mu.Unlock()
	if unlocked {
		return c.State()
	}
	ctx, cancel := context.WithTimeout(context.Background(), webstore.DefaultHTTPTimeout)
	defer cancel()
	srv, err := webstore.Inspect(ctx, c.baseURL, c.token, c.httpClient)
	c.mu.Lock()
	if err != nil {
		c.lastErr = webstore.SanitizeDeviceLabel(err.Error())
	} else {
		c.lastInspect = srv
		c.lastErr = ""
	}
	st := c.stateLocked()
	c.mu.Unlock()
	return st
}

func (c *webProfileController) Create(passphrase, deviceLabel string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ws, err := webstore.Create(ctx, webstore.Options{
		BaseURL:     c.baseURL,
		Token:       c.token,
		Passphrase:  passphrase,
		DeviceLabel: webstore.SanitizeDeviceLabel(deviceLabel),
		Iterations:  c.iterations,
		HTTP:        c.httpClient,
		OnStatus:    c.onStoreStatus,
	})
	if err != nil {
		return err
	}
	return c.attachUnlocked(ws)
}

func (c *webProfileController) Unlock(passphrase, deviceLabel string, forceTakeover bool) error {
	c.mu.Lock()
	minSeq := c.minSeq
	c.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ws, err := webstore.Open(ctx, webstore.Options{
		BaseURL:       c.baseURL,
		Token:         c.token,
		Passphrase:    passphrase,
		DeviceLabel:   webstore.SanitizeDeviceLabel(deviceLabel),
		ForceTakeover: forceTakeover,
		MinSeq:        minSeq,
		HTTP:          c.httpClient,
		OnStatus:      c.onStoreStatus,
	})
	if err != nil {
		return err
	}
	return c.attachUnlocked(ws)
}

func (c *webProfileController) attachUnlocked(ws *webstore.Store) error {
	prof, err := profile.OpenStore(ws, profile.DefaultSaveDelay)
	if err != nil {
		_ = ws.Close()
		return err
	}
	c.mu.Lock()
	old := c.pendingProf
	c.store = ws
	c.unlocked = true
	c.lastErr = ""
	if seq := ws.Seq(); seq > c.minSeq {
		c.minSeq = seq
	}
	c.pendingProf = prof
	c.pendingHome = c.origTarget
	c.hasPending = true
	if !c.managedLoop {
		c.activeProf = prof
	}
	c.mu.Unlock()
	if old != nil && old != prof {
		_ = old.Close()
	}
	c.signalReopen()
	return nil
}

func (c *webProfileController) ContinueTemporary() {
	// No-op on controller; about:webprofile navigates the tab to about:newtab.
}

func (c *webProfileController) SyncNow() error {
	c.mu.Lock()
	prof := c.activeProf
	ws := c.store
	unlocked := c.unlocked
	c.mu.Unlock()
	if !unlocked || ws == nil {
		return webstore.ErrClosed
	}
	if prof != nil && prof.Remote() {
		return prof.Flush()
	}
	return ws.Flush()
}

func (c *webProfileController) Lock() error {
	c.mu.Lock()
	if !c.unlocked {
		c.mu.Unlock()
		return nil
	}
	prof := c.activeProf
	ws := c.store
	pending := c.pendingProf
	managed := c.managedLoop
	c.mu.Unlock()

	var flushErr error
	if prof != nil && prof.Remote() {
		flushErr = prof.Flush()
	} else if ws != nil {
		flushErr = ws.Flush()
	}

	c.mu.Lock()
	if ws != nil && ws.Seq() > c.minSeq {
		c.minSeq = ws.Seq()
	}
	c.unlocked = false
	c.lastErr = ""
	c.store = nil
	c.pendingProf = nil
	c.hasPending = false
	if !managed {
		c.activeProf = nil
	} else {

		c.pendingProf = profile.OpenInMemory()
		c.pendingHome = webProfileURL
		c.hasPending = true
	}
	c.mu.Unlock()

	if pending != nil && pending != prof {
		_ = pending.Close()
	}
	if !managed {
		if prof != nil {
			_ = prof.Close()
		} else if ws != nil {
			_ = ws.Close()
		}
	} else {
		c.signalReopen()
	}
	c.sendNotice("")
	return flushErr
}

func (c *webProfileController) onStoreStatus(st webstore.Status) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.unlocked {
		return
	}
	if st.Seq > c.minSeq {
		c.minSeq = st.Seq
	}
	if st.Err != nil {
		c.lastErr = webstore.SanitizeDeviceLabel(st.Err.Error())
	} else if st.State == webstore.StateSynced {
		c.lastErr = ""
	}
	switch st.State {
	case webstore.StateOffline:
		c.sendNotice("offline")
	case webstore.StateLeaseLost:
		c.sendNotice("lease-lost")
	case webstore.StateConflict:
		c.sendNotice("conflict")
	case webstore.StateQuotaExceeded:
		c.sendNotice("quota-exceeded")
	case webstore.StateSynced:
		c.sendNotice("")
	}
}

func (c *webProfileController) sendNotice(state string) {
	select {
	case c.noticeCh <- ui.WebProfileNotice{State: state}:
	default:
		// Drop stale queued notice and keep the newest one.
		select {
		case <-c.noticeCh:
		default:
		}
		select {
		case c.noticeCh <- ui.WebProfileNotice{State: state}:
		default:
		}
	}
}

func (c *webProfileController) signalReopen() {
	select {
	case c.reopenCh <- struct{}{}:
	default:
	}
}
