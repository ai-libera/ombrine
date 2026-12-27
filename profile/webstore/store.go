package webstore

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// Options configures Open, Create and OpenOrCreate.
type Options struct {
	// BaseURL is the profile API prefix, e.g. "http://127.0.0.1:8080/profile/v1".
	BaseURL string
	// Token is the shared secret sent in X-Profile-Token.
	Token string
	// Passphrase unlocks or initializes the encrypted profile.
	Passphrase string
	// DeviceLabel is an optional non-secret display label for lease
	// conflict messages (empty by default so no device info is sent).
	DeviceLabel string
	// ForceTakeover replaces an active lease held by another device
	// (only after the passphrase has been cryptographically verified).
	ForceTakeover bool
	// Iterations sets the PBKDF2-HMAC-SHA256 iteration count when
	// creating a new profile (default DefaultIterations).
	Iterations int
	// MinSeq rejects any server manifest with seq < MinSeq (rollback
	// check when the caller remembers a prior sequence number).
	MinSeq uint64
	// SaveDelay debounces writes into batched commits (default 1s).
	SaveDelay time.Duration
	// RetryBase and RetryMax bound offline retry backoff.
	RetryBase time.Duration
	RetryMax  time.Duration
	// HTTP overrides the default http.Client (tests). Redirects are
	// always refused regardless of HTTP.CheckRedirect.
	HTTP *http.Client
	// OnStatus is invoked outside internal locks when sync state changes.
	OnStatus func(Status)
}

func (o *Options) withDefaults() {
	if o.Iterations == 0 {
		o.Iterations = DefaultIterations
	}
	if o.SaveDelay <= 0 {
		o.SaveDelay = DefaultSaveDelay
	}
	if o.RetryBase <= 0 {
		o.RetryBase = DefaultRetryBase
	}
	if o.RetryMax <= 0 {
		o.RetryMax = DefaultRetryMax
	}
	if o.RetryMax < o.RetryBase {
		o.RetryMax = o.RetryBase
	}
}

// pendingCommit records an encrypted commit whose HTTP response was
// lost to a transient network error, allowing recovery to distinguish
// our own landed commit from a genuine conflict by another device.
type pendingCommit struct {
	seq            uint64
	manifestSHA256 string
	manifest       *Manifest
	dirtySnap      map[string][]byte
	delSnap        map[string]bool
}

// Enforce a separate memory budget even if the server advertises a larger quota.
const maxCacheBytes = 96 << 20

// Store is an end-to-end encrypted, lease-protected remote BlobStore.
// All methods are goroutine-safe.
type Store struct {
	client *Client
	opts   Options

	needsGC bool       // guarded by syncMu until a complete batch lands
	syncMu  sync.Mutex // serializes network sync/commit/renew/gc operations

	mu          sync.Mutex
	meta        Meta
	keys        *Keys
	leaseID     string
	leaseExpiry time.Time
	manifest    *Manifest
	lastSeenSeq uint64
	usedBytes   int64
	quotaBytes  int64

	cacheBytes int
	cache      map[string][]byte // decrypted plaintext cache
	dirty      map[string]bool   // logical keys modified since last commit
	deleted    map[string]bool   // logical keys deleted since last commit
	syncing    bool              // true while FlushContext has a commit in flight
	inFlight   *pendingCommit    // last commit whose response was lost transiently

	state      State
	lastErr    error
	retryDelay time.Duration
	saveTimer  *time.Timer
	retryTimer *time.Timer
	stopCh     chan struct{}
	renewDone  chan struct{}
	closed     bool
	closeOnce  sync.Once
	closeErr   error
}

// Inspect queries the server's /status endpoint without requiring a
// passphrase so the unlock UI knows whether the profile exists and
// whether another device holds its lease.
func Inspect(ctx context.Context, baseURL, token string, httpClient *http.Client) (*ServerStatus, error) {
	c := &Client{BaseURL: baseURL, Token: token, HTTP: httpClient}
	st, err := c.Status(ctx)
	if err != nil {
		return nil, err
	}
	out := &ServerStatus{
		Initialized: st.Initialized,
		UsedBytes:   st.UsedBytes,
		QuotaBytes:  st.QuotaBytes,
	}
	if st.Meta != nil {
		if err := st.Meta.Validate(); err != nil {
			return nil, err
		}
		out.Seq = st.Meta.Seq
	}
	if st.Lease != nil && st.Lease.Held {
		out.LeaseHeld = true
		out.DeviceLabel = st.Lease.DeviceLabel
		out.ExpiresAt = st.Lease.ExpiresAt
	}
	return out, nil
}

// OpenOrCreate opens an existing encrypted profile on the server, or
// initializes a brand-new one if none exists yet.
func OpenOrCreate(ctx context.Context, opts Options) (*Store, error) {
	opts.withDefaults()
	c := &Client{BaseURL: opts.BaseURL, Token: opts.Token, HTTP: opts.HTTP}
	st, err := c.Status(ctx)
	if err != nil {
		return nil, err
	}
	if !st.Initialized {
		return Create(ctx, opts)
	}
	return openWithStatus(ctx, c, st, opts)
}

// Create initializes a new encrypted profile on the server and acquires
// its initial lease.
func Create(ctx context.Context, opts Options) (*Store, error) {
	opts.withDefaults()
	if err := ValidatePassphrase(opts.Passphrase); err != nil {
		return nil, err
	}
	if opts.Iterations < MinIterations || opts.Iterations > MaxIterations {
		return nil, errors.New("webstore: KDF iterations out of bounds")
	}
	profileID, err := randomHexID()
	if err != nil {
		return nil, err
	}
	leaseID, err := randomHexID()
	if err != nil {
		return nil, err
	}
	salt, err := randomBytes(SaltBytes)
	if err != nil {
		return nil, err
	}
	meta := Meta{
		Version:   FormatVersion,
		ProfileID: profileID,
		KDFAlg:    KDFPBKDF2SHA256,
		KDFIter:   opts.Iterations,
		Salt:      salt,
		Seq:       1,
		CreatedAt: time.Now().UTC().Truncate(time.Second),
	}
	keys, err := DeriveKeys(opts.Passphrase, meta)
	if err != nil {
		return nil, err
	}
	m := &Manifest{
		Version:   FormatVersion,
		ProfileID: profileID,
		Seq:       1,
		UpdatedAt: time.Now().UTC().Unix(),
		Entries:   map[string]Entry{},
	}
	manEnv, err := EncryptManifest(keys, meta, m)
	if err != nil {
		keys.Zero()
		return nil, err
	}
	c := &Client{BaseURL: opts.BaseURL, Token: opts.Token, HTTP: opts.HTTP}
	lr, err := c.Init(ctx, meta, leaseID, opts.DeviceLabel, manEnv, nil)
	if err != nil {
		keys.Zero()
		return nil, err
	}
	if lr.Seq != 1 {
		_ = c.ReleaseLease(ctx, leaseID)
		keys.Zero()
		return nil, ErrRollback
	}
	s := newStore(c, opts, meta, keys, leaseID, lr, m)
	s.startRenewLoop()
	s.emitStatus()
	return s, nil
}

// Open unlocks an existing encrypted profile on the server, verifies
// the passphrase against the manifest BEFORE acquiring or taking over
// any lease, and validates the manifest against rollback and tampering.
func Open(ctx context.Context, opts Options) (*Store, error) {
	opts.withDefaults()
	c := &Client{BaseURL: opts.BaseURL, Token: opts.Token, HTTP: opts.HTTP}
	st, err := c.Status(ctx)
	if err != nil {
		return nil, err
	}
	if !st.Initialized || st.Meta == nil {
		return nil, ErrNotInitialized
	}
	return openWithStatus(ctx, c, st, opts)
}

func openWithStatus(ctx context.Context, c *Client, st *statusResp, opts Options) (*Store, error) {
	if st.Meta == nil {
		return nil, ErrNotInitialized
	}
	meta := *st.Meta
	if err := meta.Validate(); err != nil {
		return nil, err
	}
	if meta.Seq == 0 || meta.Seq < opts.MinSeq {
		return nil, ErrRollback
	}
	keys, err := DeriveKeys(opts.Passphrase, meta)
	if err != nil {
		return nil, err
	}

	// Verify the passphrase against the current manifest BEFORE
	// acquiring or forcing a lease so a wrong passphrase can never
	// evict another device's active lease.
	manEnv, err := c.FetchManifest(ctx, "")
	if err != nil {
		keys.Zero()
		return nil, err
	}
	m, err := DecryptManifest(keys, meta, manEnv)
	if err != nil {
		keys.Zero()
		return nil, err
	}
	if m.Seq < meta.Seq || m.Seq < opts.MinSeq {
		keys.Zero()
		return nil, ErrRollback
	}

	leaseID, err := randomHexID()
	if err != nil {
		keys.Zero()
		return nil, err
	}
	lr, err := c.AcquireLease(ctx, leaseID, opts.DeviceLabel, opts.ForceTakeover)
	if err != nil {
		keys.Zero()
		return nil, err
	}
	if lr.Seq < m.Seq || lr.Seq < meta.Seq || lr.Seq < opts.MinSeq {
		_ = c.ReleaseLease(ctx, leaseID)
		keys.Zero()
		return nil, ErrRollback
	}
	// If another device committed between our pre-check and lease
	// acquisition, re-fetch and authenticate the manifest at lr.Seq.
	if lr.Seq > m.Seq {
		manEnv2, err := c.FetchManifest(ctx, leaseID)
		if err != nil {
			_ = c.ReleaseLease(ctx, leaseID)
			keys.Zero()
			return nil, err
		}
		m2, err := DecryptManifest(keys, meta, manEnv2)
		if err != nil {
			_ = c.ReleaseLease(ctx, leaseID)
			keys.Zero()
			return nil, ErrTampered
		}
		if m2.Seq != lr.Seq {
			_ = c.ReleaseLease(ctx, leaseID)
			keys.Zero()
			return nil, ErrRollback
		}
		m = m2
	}
	meta.Seq = m.Seq
	s := newStore(c, opts, meta, keys, leaseID, lr, m)
	// Best-effort orphan cleanup while zero uploads are in flight.
	_ = s.GC(ctx)
	s.startRenewLoop()
	s.emitStatus()
	return s, nil
}

func newStore(c *Client, opts Options, meta Meta, keys *Keys, leaseID string, lr *leaseResp, m *Manifest) *Store {
	opts.Passphrase = ""
	return &Store{
		client:      c,
		opts:        opts,
		meta:        meta,
		keys:        keys,
		leaseID:     leaseID,
		leaseExpiry: lr.ExpiresAt,
		manifest:    m,
		lastSeenSeq: m.Seq,
		usedBytes:   lr.UsedBytes,
		quotaBytes:  lr.QuotaBytes,
		cache:       map[string][]byte{},
		dirty:       map[string]bool{},
		deleted:     map[string]bool{},
		state:       StateSynced,
		retryDelay:  opts.RetryBase,
		stopCh:      make(chan struct{}),
		renewDone:   make(chan struct{}),
	}
}

// Seq returns the highest authenticated manifest sequence seen by s.
func (s *Store) Seq() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastSeenSeq
}

// VaultKey returns a copy of the profile's vault-wrapping subkey (or
// nil if closed). Caller must clear the returned slice after use.
func (s *Store) VaultKey() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.keys == nil {
		return nil
	}
	return s.keys.VaultKey()
}

// Status returns the current sync health snapshot.
func (s *Store) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.statusLocked()
}

func (s *Store) statusLocked() Status {
	var updated time.Time
	if s.manifest != nil && s.manifest.UpdatedAt > 0 {
		updated = time.Unix(s.manifest.UpdatedAt, 0).UTC()
	}
	return Status{
		State:      s.state,
		Seq:        s.lastSeenSeq,
		UpdatedAt:  updated,
		Pending:    len(s.dirty) + len(s.deleted),
		UsedBytes:  s.usedBytes,
		QuotaBytes: s.quotaBytes,
		Err:        s.lastErr,
	}
}

func (s *Store) emitStatus() {
	if s.opts.OnStatus == nil {
		return
	}
	s.opts.OnStatus(s.Status())
}

// GC asks the server to delete any unreferenced orphan blobs left by a
// prior crashed upload or commit. Only opaque 32-hex blob IDs are sent.
func (s *Store) GC(ctx context.Context) error {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	return s.collect(ctx)
}

// collect runs under syncMu. A lost commit reply must be reconciled first.
func (s *Store) collect(ctx context.Context) error {
	s.mu.Lock()
	if s.closed || s.state == StateLeaseLost || s.state == StateConflict || s.inFlight != nil {
		s.mu.Unlock()
		return nil
	}
	leaseID := s.leaseID
	seq := s.manifest.Seq
	keep := make([]string, 0, len(s.manifest.Entries))
	for _, e := range s.manifest.Entries {
		keep = append(keep, e.BlobID)
	}
	s.mu.Unlock()

	sort.Strings(keep)
	res, err := s.client.GC(ctx, leaseID, seq, keep)
	if err != nil || res == nil {
		return err
	}
	s.mu.Lock()
	s.needsGC = false
	s.usedBytes = res.UsedBytes
	s.quotaBytes = res.QuotaBytes
	s.mu.Unlock()
	return nil
}

// Get implements profile.BlobStore.
func (s *Store) Get(key string) ([]byte, error) {
	if !ValidLogicalKey(key) {
		return nil, ErrInvalidKey
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, ErrClosed
	}
	if s.deleted[key] {
		s.mu.Unlock()
		return nil, nil
	}
	if data, ok := s.cache[key]; ok {
		out := cloneNonNil(data)
		s.mu.Unlock()
		return out, nil
	}
	entry, ok := s.manifest.Entries[key]
	if !ok {
		s.mu.Unlock()
		return nil, nil
	}
	profileID := s.meta.ProfileID
	leaseID := s.leaseID
	keys := s.keys
	s.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), DefaultHTTPTimeout)
	defer cancel()
	raw, err := s.client.FetchBlob(ctx, leaseID, entry.BlobID)
	if err != nil {
		return nil, err
	}
	if !equalDigest(sha256Hex(raw), entry.SHA256) {
		return nil, ErrTampered
	}
	plain, err := DecryptBlob(keys, profileID, entry.BlobID, key, entry.Version, raw)
	if err != nil {
		return nil, err
	}
	if len(plain) != entry.Size {
		return nil, ErrTampered
	}
	s.mu.Lock()
	if !s.closed && !s.dirty[key] && !s.deleted[key] && s.manifest.Entries[key] == entry {
		s.cacheLocked(key, plain)
	}
	s.mu.Unlock()
	return plain, nil
}

func cloneNonNil(b []byte) []byte {
	if len(b) == 0 {
		return []byte{}
	}
	return bytes.Clone(b)
}

// cacheLocked can discard clean entries, but dirty data is the only copy.
func (s *Store) cacheLocked(key string, data []byte) bool {
	needed := len(data) - len(s.cache[key])
	if s.cacheBytes+needed > maxCacheBytes {
		for k, b := range s.cache {
			if k != key && !s.dirty[k] {
				s.cacheBytes -= len(b)
				delete(s.cache, k)
				if s.cacheBytes+needed <= maxCacheBytes {
					break
				}
			}
		}
	}
	if s.cacheBytes+needed > maxCacheBytes {
		return false
	}
	s.cacheBytes += needed
	s.cache[key] = cloneNonNil(data)
	return true
}

// Put implements profile.BlobStore. Writes always update the local
// cache immediately and schedule a debounced batch commit; temporary
// server outages never block or fail Put.
func (s *Store) Put(key string, data []byte) error {
	if !ValidLogicalKey(key) {
		return ErrInvalidKey
	}
	if len(data) > MaxPlainBytes {
		return ErrTooLarge
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrClosed
	}
	if _, exists := s.manifest.Entries[key]; !exists && !s.dirty[key] && len(s.manifest.Entries)+len(s.dirty) >= MaxObjects {
		s.mu.Unlock()
		return ErrTooLarge
	}
	if !s.cacheLocked(key, data) {
		s.mu.Unlock()
		return ErrQuotaExceeded
	}
	s.dirty[key] = true
	delete(s.deleted, key)
	if s.state == StateSynced {
		s.state = StatePending
	}
	s.scheduleSaveLocked()
	s.mu.Unlock()
	return nil
}

// Delete implements profile.BlobStore.
func (s *Store) Delete(key string) error {
	if !ValidLogicalKey(key) {
		return ErrInvalidKey
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrClosed
	}
	s.cacheBytes -= len(s.cache[key])
	delete(s.cache, key)
	wasDirty := s.dirty[key]
	delete(s.dirty, key)
	if _, exists := s.manifest.Entries[key]; exists || (wasDirty && (s.syncing || s.inFlight != nil)) {
		s.deleted[key] = true
		if s.state == StateSynced {
			s.state = StatePending
		}
		s.scheduleSaveLocked()
	}
	s.mu.Unlock()
	return nil
}

// List implements profile.BlobStore.
func (s *Store) List(prefix string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrClosed
	}
	seen := make(map[string]struct{}, len(s.manifest.Entries)+len(s.dirty))
	for k := range s.manifest.Entries {
		if !s.deleted[k] && strings.HasPrefix(k, prefix) {
			seen[k] = struct{}{}
		}
	}
	for k := range s.dirty {
		if strings.HasPrefix(k, prefix) {
			seen[k] = struct{}{}
		}
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out, nil
}

func (s *Store) scheduleSaveLocked() {
	if s.closed || s.state == StateLeaseLost || s.state == StateConflict {
		return
	}
	if s.saveTimer == nil {
		s.saveTimer = time.AfterFunc(s.opts.SaveDelay, func() {
			_ = s.Flush()
		})
	}
}

func (s *Store) scheduleRetryLocked() {
	if s.closed || s.state == StateLeaseLost || s.state == StateConflict {
		return
	}
	if s.retryTimer != nil {
		return
	}
	d := s.retryDelay
	s.retryDelay *= 2
	if s.retryDelay > s.opts.RetryMax {
		s.retryDelay = s.opts.RetryMax
	}
	s.retryTimer = time.AfterFunc(d, func() {
		s.mu.Lock()
		s.retryTimer = nil
		s.mu.Unlock()
		_ = s.Flush()
	})
}

// Flush immediately pushes all queued Put/Delete operations in one
// atomic encrypted manifest commit.
func (s *Store) Flush() error {
	ctx, cancel := context.WithTimeout(context.Background(), DefaultHTTPTimeout)
	defer cancel()
	return s.FlushContext(ctx)
}

// Keep staged uploads across a short burst limit. wasmdemo sends Retry-After: 1.
func waitForRateLimit(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(time.Second):
		return true
	}
}

// FlushContext is Flush with a caller-supplied context.
func (s *Store) FlushContext(ctx context.Context) error {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	s.mu.Lock()
	if s.saveTimer != nil {
		s.saveTimer.Stop()
		s.saveTimer = nil
	}
	if s.closed {
		s.mu.Unlock()
		return ErrClosed
	}
	if s.state == StateLeaseLost {
		s.mu.Unlock()
		return ErrLeaseLost
	}
	if s.state == StateConflict {
		s.mu.Unlock()
		return ErrConflict
	}
	if len(s.dirty) == 0 && len(s.deleted) == 0 && s.inFlight == nil && !s.needsGC {
		s.mu.Unlock()
		return nil
	}

	meta := s.meta
	keys := s.keys
	leaseID := s.leaseID
	expectedSeq := s.manifest.Seq
	wasOffline := s.state == StateOffline || s.inFlight != nil || s.needsGC
	inFlight := s.inFlight
	s.syncing = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.syncing = false
		s.mu.Unlock()
	}()

	// When recovering from offline or an uncertain in-flight commit,
	// re-acquire our lease and check server seq before pushing.
	if wasOffline {
		lr, err := s.client.AcquireLease(ctx, leaseID, s.opts.DeviceLabel, false)
		if err != nil {
			return s.handleSyncError(err)
		}
		if lr.Seq < expectedSeq {
			_ = s.client.ReleaseLease(ctx, leaseID)
			s.setTerminalState(StateConflict, ErrRollback)
			return ErrRollback
		}
		if lr.Seq > expectedSeq {
			// Check whether lr.Seq is actually our own previous commit
			// whose HTTP response was lost to a network drop.
			if inFlight != nil && lr.Seq == inFlight.seq {
				manEnv, ferr := s.client.FetchManifest(ctx, leaseID)
				if ferr != nil {
					return s.handleSyncError(ferr)
				}
				if equalDigest(sha256Hex(manEnv), inFlight.manifestSHA256) {
					s.applyCommitted(inFlight.manifest, lr.Seq, lr.ExpiresAt, lr.UsedBytes, lr.QuotaBytes, inFlight.dirtySnap, inFlight.delSnap)
					expectedSeq = lr.Seq
					meta.Seq = lr.Seq
				} else {
					_ = s.client.ReleaseLease(ctx, leaseID)
					s.setTerminalState(StateConflict, ErrConflict)
					return ErrConflict
				}
			} else {
				_ = s.client.ReleaseLease(ctx, leaseID)
				s.setTerminalState(StateConflict, ErrConflict)
				return ErrConflict
			}
		} else {
			// Server still at expectedSeq: any prior inFlight did not land.
			s.mu.Lock()
			s.inFlight = nil
			s.leaseExpiry = lr.ExpiresAt
			s.usedBytes = lr.UsedBytes
			s.quotaBytes = lr.QuotaBytes
			s.mu.Unlock()
		}
	}

	if s.needsGC {
		if err := s.collect(ctx); err != nil {
			return s.handleSyncError(err)
		}
	}
	// Snapshot dirty/deleted sets (may now be empty if inFlight recovery
	// cleared everything).
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrClosed
	}
	if len(s.dirty) == 0 && len(s.deleted) == 0 {
		s.state = StateSynced
		s.lastErr = nil
		s.mu.Unlock()
		s.emitStatus()
		return nil
	}
	// Cache values are immutable until Close. Put replaces the slice.
	dirtySnap := make(map[string][]byte, len(s.dirty))
	for k := range s.dirty {
		dirtySnap[k] = s.cache[k]
	}
	delSnap := make(map[string]bool, len(s.deleted))
	for k := range s.deleted {
		delSnap[k] = true
	}
	baseEntries := make(map[string]Entry, len(s.manifest.Entries))
	for k, e := range s.manifest.Entries {
		baseEntries[k] = e
	}
	expectedSeq = s.manifest.Seq
	s.mu.Unlock()

	// Encrypt dirty blobs with fresh random opaque IDs and incremented versions.
	nextEntries := make(map[string]Entry, len(baseEntries)+len(dirtySnap))
	for k, e := range baseEntries {
		nextEntries[k] = e
	}
	inlineBlobs := make(map[string][]byte)
	// Two 4 MiB payloads (manifest and blobs) leave room for base64,
	// IDs and JSON within the server's 12 MiB request limit.
	inlineRemaining := 4 << 20
	var uploaded []string
	var deleteBlobs []string

	for k := range delSnap {
		if old, ok := nextEntries[k]; ok {
			deleteBlobs = append(deleteBlobs, old.BlobID)
			delete(nextEntries, k)
		}
	}
	for k, plain := range dirtySnap {
		var nextVer uint64 = 1
		if old, ok := baseEntries[k]; ok {
			nextVer = old.Version + 1
			deleteBlobs = append(deleteBlobs, old.BlobID)
		}
		blobID, err := randomHexID()
		if err != nil {
			return err
		}
		env, err := EncryptBlob(keys, meta.ProfileID, blobID, k, nextVer, plain)
		if err != nil {
			return err
		}
		nextEntries[k] = Entry{
			BlobID:  blobID,
			Version: nextVer,
			Size:    len(plain),
			SHA256:  sha256Hex(env),
		}
		if len(env) <= InlineBlobLimit && len(env) <= inlineRemaining {
			inlineRemaining -= len(env)
			inlineBlobs[blobID] = env
		} else {
			// Stream one envelope at a time. Even a failed PUT may have landed.
			s.needsGC = true
			err = s.client.PutBlob(ctx, leaseID, blobID, env)
			if errors.Is(err, ErrRateLimited) && waitForRateLimit(ctx) {
				err = s.client.PutBlob(ctx, leaseID, blobID, env)
			}
			if err != nil {
				return s.handleSyncError(err)
			}
			uploaded = append(uploaded, blobID)
		}
	}

	nextManifest := &Manifest{
		Version:   FormatVersion,
		ProfileID: meta.ProfileID,
		Seq:       expectedSeq + 1,
		UpdatedAt: time.Now().UTC().Unix(),
		Entries:   nextEntries,
	}
	manEnv, err := EncryptManifest(keys, meta, nextManifest)
	if err != nil {
		return err
	}

	// Record inFlight before POST /commit so a lost response can be
	// verified against GET /manifest on reconnect.
	pending := &pendingCommit{
		seq:            nextManifest.Seq,
		manifestSHA256: sha256Hex(manEnv),
		manifest:       nextManifest,
		dirtySnap:      dirtySnap,
		delSnap:        delSnap,
	}
	s.mu.Lock()
	s.inFlight = pending
	s.mu.Unlock()

	commit := func() (*commitResp, error) {
		return s.client.Commit(ctx, leaseID, expectedSeq, nextManifest.Seq, manEnv, inlineBlobs, deleteBlobs, uploaded)
	}
	cr, err := commit()
	if errors.Is(err, ErrRateLimited) && waitForRateLimit(ctx) {
		cr, err = commit()
	}
	if err != nil {
		if !isTransient(err) {
			s.mu.Lock()
			s.inFlight = nil
			s.mu.Unlock()
		}
		return s.handleSyncError(err)
	}
	if cr.Seq != nextManifest.Seq {
		s.mu.Lock()
		s.inFlight = nil
		s.mu.Unlock()
		s.setTerminalState(StateConflict, ErrRollback)
		return ErrRollback
	}
	s.applyCommitted(nextManifest, cr.Seq, cr.ExpiresAt, cr.UsedBytes, cr.QuotaBytes, dirtySnap, delSnap)
	return nil
}

func (s *Store) applyCommitted(nextManifest *Manifest, seq uint64, expiresAt time.Time, usedBytes, quotaBytes int64, dirtySnap map[string][]byte, delSnap map[string]bool) {
	s.mu.Lock()
	s.inFlight = nil
	s.needsGC = false
	s.manifest = nextManifest
	s.meta.Seq = seq
	s.lastSeenSeq = seq
	s.leaseExpiry = expiresAt
	s.usedBytes = usedBytes
	s.quotaBytes = quotaBytes
	s.retryDelay = s.opts.RetryBase
	s.lastErr = nil
	for k, snap := range dirtySnap {
		if s.dirty[k] && bytes.Equal(s.cache[k], snap) {
			delete(s.dirty, k)
		}
	}
	for k := range delSnap {
		if s.deleted[k] {
			delete(s.deleted, k)
		}
	}
	if len(s.dirty) == 0 && len(s.deleted) == 0 {
		s.state = StateSynced
	} else {
		s.state = StatePending
		s.scheduleSaveLocked()
	}
	s.mu.Unlock()
	s.emitStatus()
}

func (s *Store) setTerminalState(st State, err error) {
	s.mu.Lock()
	s.state = st
	s.lastErr = err
	s.inFlight = nil
	if s.saveTimer != nil {
		s.saveTimer.Stop()
		s.saveTimer = nil
	}
	if s.retryTimer != nil {
		s.retryTimer.Stop()
		s.retryTimer = nil
	}
	s.mu.Unlock()
	s.emitStatus()
}

func (s *Store) handleSyncError(err error) error {
	switch {
	case errors.Is(err, ErrLeaseLost) || errors.Is(err, ErrLeaseHeld):
		s.setTerminalState(StateLeaseLost, ErrLeaseLost)
		return ErrLeaseLost
	case errors.Is(err, ErrConflict):
		s.setTerminalState(StateConflict, err)
		return err
	case errors.Is(err, ErrQuotaExceeded), errors.Is(err, ErrTooLarge):
		s.needsGC = true
		s.mu.Lock()
		s.state = StateQuotaExceeded
		s.lastErr = err
		s.mu.Unlock()
		s.emitStatus()
		return err
	case isTransient(err):
		s.mu.Lock()
		s.state = StateOffline
		s.lastErr = err
		s.scheduleRetryLocked()
		s.mu.Unlock()
		s.emitStatus()
		return err
	default:
		s.mu.Lock()
		s.lastErr = err
		s.mu.Unlock()
		s.emitStatus()
		return err
	}
}

func clampRenewInterval(expiry time.Time) time.Duration {
	interval := DefaultLeaseTTL / 3
	if !expiry.IsZero() {
		if ttl := time.Until(expiry); ttl > 0 {
			interval = ttl / 3
		}
	}
	if interval < MinRenewInterval {
		interval = MinRenewInterval
	}
	if interval > MaxRenewInterval {
		interval = MaxRenewInterval
	}
	return interval
}

func (s *Store) startRenewLoop() {
	go func() {
		defer close(s.renewDone)
		s.mu.Lock()
		interval := clampRenewInterval(s.leaseExpiry)
		s.mu.Unlock()
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-s.stopCh:
				return
			case <-t.C:
				s.renewOnce()
			}
		}
	}()
}

func (s *Store) renewOnce() {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	s.mu.Lock()
	if s.closed || s.state == StateLeaseLost || s.state == StateConflict {
		s.mu.Unlock()
		return
	}
	leaseID := s.leaseID
	expectedSeq := s.lastSeenSeq
	inFlight := s.inFlight
	s.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), DefaultHTTPTimeout)
	defer cancel()
	lr, err := s.client.AcquireLease(ctx, leaseID, s.opts.DeviceLabel, false)
	if err != nil {
		_ = s.handleSyncError(err)
		return
	}
	if lr.Seq < expectedSeq {
		_ = s.client.ReleaseLease(ctx, leaseID)
		s.setTerminalState(StateConflict, ErrRollback)
		return
	}
	if lr.Seq > expectedSeq {
		if inFlight != nil && lr.Seq == inFlight.seq {
			// Let FlushContext verify and reconcile our in-flight commit.
			go func() { _ = s.Flush() }()
			return
		}
		_ = s.client.ReleaseLease(ctx, leaseID)
		s.setTerminalState(StateConflict, ErrConflict)
		return
	}
	s.mu.Lock()
	s.leaseExpiry = lr.ExpiresAt
	s.usedBytes = lr.UsedBytes
	s.quotaBytes = lr.QuotaBytes
	wasOffline := s.state == StateOffline
	if wasOffline && len(s.dirty) == 0 && len(s.deleted) == 0 && s.inFlight == nil {
		s.state = StateSynced
		s.lastErr = nil
		s.retryDelay = s.opts.RetryBase
	}
	hasPending := len(s.dirty) > 0 || len(s.deleted) > 0 || s.inFlight != nil
	s.mu.Unlock()
	if wasOffline && hasPending {
		go func() { _ = s.Flush() }()
	} else if wasOffline {
		s.emitStatus()
	}
}

// Close flushes pending writes (best effort), releases the server
// lease, stops background timers and zeroes derived key material.
func (s *Store) Close() error {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		if s.saveTimer != nil {
			s.saveTimer.Stop()
			s.saveTimer = nil
		}
		if s.retryTimer != nil {
			s.retryTimer.Stop()
			s.retryTimer = nil
		}
		s.mu.Unlock()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		flushErr := s.FlushContext(ctx)
		cancel()

		s.mu.Lock()
		s.closed = true
		if s.retryTimer != nil {
			s.retryTimer.Stop()
		}
		if s.saveTimer != nil {
			s.saveTimer.Stop()
		}
		s.state = StateClosed
		leaseID := s.leaseID
		close(s.stopCh)
		s.mu.Unlock()

		<-s.renewDone
		s.syncMu.Lock()
		defer s.syncMu.Unlock()

		relCtx, relCancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = s.client.ReleaseLease(relCtx, leaseID)
		relCancel()

		s.mu.Lock()
		s.keys.Zero()
		s.cacheBytes = 0
		if s.inFlight != nil {
			for _, b := range s.inFlight.dirtySnap {
				clear(b)
			}
			s.inFlight = nil
		}
		for k, v := range s.cache {
			clear(v)
			delete(s.cache, k)
		}
		s.mu.Unlock()
		s.emitStatus()
		s.closeErr = flushErr
	})
	return s.closeErr
}
