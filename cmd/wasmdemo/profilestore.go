package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"browser/profile/webstore"
)

const (
	defaultProfileQuota   = 128 << 20 // 128 MiB
	minProfileQuota       = 1 << 20   // 1 MiB
	maxProfileQuota       = 1 << 30   // 1 GiB
	defaultLeaseTTL       = 60 * time.Second
	minLeaseTTL           = 5 * time.Second
	maxLeaseTTL           = 10 * time.Minute
	maxCommitBodyBytes    = webstore.MaxManifestBytes + (8 << 20)
	maxObjectEnvelopeSize = webstore.MaxObjectBytes + 1024
	maxManifestEnvSize    = webstore.MaxManifestBytes + 1024
	maxMetaFileSize       = 64 << 10
	defaultRatePerSec     = 20.0
	defaultRateBurst      = 60.0
)

type leaseRecord struct {
	LeaseID     string    `json:"leaseId"`
	DeviceLabel string    `json:"deviceLabel,omitempty"`
	AcquiredAt  time.Time `json:"acquiredAt"`
	ExpiresAt   time.Time `json:"expiresAt"`
}

// profileStore persists one end-to-end encrypted WebAssembly profile on
// the host PC. It never sees plaintext profile data, exact file sizes or
// logical file names: only meta.json (public KDF params + seq),
// lease.json, manifest.bin, and immutable objects/<32-hex>.bin envelopes.
type profileStore struct {
	dir        string
	objectsDir string
	quotaBytes int64
	leaseTTL   time.Duration
	now        func() time.Time

	mu              sync.RWMutex
	metadataPending bool // manifest advanced before a failed metadata write
	initialized     bool
	meta            webstore.Meta
	lease           *leaseRecord
	objSizes        map[string]int64 // blobID -> on-disk bytes
	manifestLen     int64
	usedBytes       int64

	rateMu     sync.Mutex
	rateTokens float64
	rateLast   time.Time
	ratePerSec float64
	rateBurst  float64
}

func newProfileStore(dir string, quotaBytes int64, leaseTTL time.Duration) (*profileStore, error) {
	if dir == "" {
		return nil, errors.New("profile-dir is empty")
	}
	if quotaBytes <= 0 {
		quotaBytes = defaultProfileQuota
	}
	if quotaBytes > maxProfileQuota {
		quotaBytes = maxProfileQuota
	}
	if leaseTTL <= 0 {
		leaseTTL = defaultLeaseTTL
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	_ = os.Chmod(dir, 0o700)
	objDir := filepath.Join(dir, "objects")
	if err := os.MkdirAll(objDir, 0o700); err != nil {
		return nil, err
	}
	_ = os.Chmod(objDir, 0o700)

	ps := &profileStore{
		dir:        dir,
		objectsDir: objDir,
		quotaBytes: quotaBytes,
		leaseTTL:   leaseTTL,
		now:        time.Now,
		objSizes:   map[string]int64{},
		rateTokens: defaultRateBurst,
		rateLast:   time.Now(),
		ratePerSec: defaultRatePerSec,
		rateBurst:  defaultRateBurst,
	}
	if err := ps.loadExisting(); err != nil {
		return nil, err
	}
	return ps, nil
}

func readFileCapped(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s exceeds %d-byte limit", filepath.Base(path), limit)
	}
	return data, nil
}

func cleanStaleTemps(dir string) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range ents {
		name := e.Name()
		if strings.HasPrefix(name, ".") && strings.Contains(name, ".tmp-") {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
}

func (ps *profileStore) loadExisting() error {
	cleanStaleTemps(ps.dir)
	cleanStaleTemps(ps.objectsDir)

	metaBytes, err := readFileCapped(filepath.Join(ps.dir, "meta.json"), maxMetaFileSize)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil {
		var m webstore.Meta
		if err := json.Unmarshal(metaBytes, &m); err != nil {
			return fmt.Errorf("corrupt meta.json: %w", err)
		}
		if err := m.Validate(); err != nil {
			return fmt.Errorf("invalid meta.json: %w", err)
		}
		manBytes, err := readFileCapped(filepath.Join(ps.dir, "manifest.bin"), maxManifestEnvSize)
		if err != nil {
			return fmt.Errorf("missing or invalid manifest.bin: %w", err)
		}
		manSeq, err := webstore.ManifestEnvelopeSeq(manBytes)
		if err != nil {
			return fmt.Errorf("corrupt manifest.bin header: %w", err)
		}
		// Crash recovery: if power failed after replacing manifest.bin
		// at seq+1 and before rewriting meta.json, roll meta.Seq forward
		// to match the durable manifest.
		if manSeq == m.Seq+1 {
			m.Seq = manSeq
			if updated, merr := json.Marshal(m); merr == nil {
				_ = writeFileAtomic(filepath.Join(ps.dir, "meta.json"), updated)
			}
		} else if manSeq != m.Seq {
			return fmt.Errorf("meta.json seq (%d) disagrees with manifest.bin seq (%d)", m.Seq, manSeq)
		}
		ps.initialized = true
		ps.meta = m
		ps.manifestLen = int64(len(manBytes))
		ps.usedBytes += ps.manifestLen
	}
	if leaseBytes, err := readFileCapped(filepath.Join(ps.dir, "lease.json"), maxMetaFileSize); err == nil && len(leaseBytes) > 0 {
		var lr leaseRecord
		if json.Unmarshal(leaseBytes, &lr) == nil && webstore.ValidHexID(lr.LeaseID) {
			lr.DeviceLabel = webstore.SanitizeDeviceLabel(lr.DeviceLabel)
			ps.lease = &lr
		}
	}
	ents, err := os.ReadDir(ps.objectsDir)
	if err != nil {
		return err
	}
	for _, e := range ents {
		name := e.Name()
		if !strings.HasSuffix(name, ".bin") {
			continue
		}
		id := strings.TrimSuffix(name, ".bin")
		if !webstore.ValidHexID(id) {
			continue
		}
		fi, err := e.Info()
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		ps.objSizes[id] = fi.Size()
		ps.usedBytes += fi.Size()
	}
	return nil
}

func (ps *profileStore) allowRate() bool {
	ps.rateMu.Lock()
	defer ps.rateMu.Unlock()
	now := ps.now()
	elapsed := now.Sub(ps.rateLast).Seconds()
	if elapsed > 0 {
		ps.rateTokens += elapsed * ps.ratePerSec
		if ps.rateTokens > ps.rateBurst {
			ps.rateTokens = ps.rateBurst
		}
		ps.rateLast = now
	}
	if ps.rateTokens < 1 {
		return false
	}
	ps.rateTokens -= 1
	return true
}

func (ps *profileStore) activeLeaseLocked(now time.Time) *leaseRecord {
	if ps.lease == nil || !now.Before(ps.lease.ExpiresAt) {
		return nil
	}
	return ps.lease
}

func (ps *profileStore) requireLeaseLocked(leaseID string, now time.Time) bool {
	if !webstore.ValidHexID(leaseID) {
		return false
	}
	l := ps.activeLeaseLocked(now)
	if l == nil {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(l.LeaseID), []byte(leaseID)) == 1
}

// refuseProfile enforces Host, Fetch Metadata and Origin protections:
// rejects cross-origin, cross-site, same-site, top-level navigation
// (Sec-Fetch-Site: none), non-fetch modes, and DNS rebinding hosts.
func (s *server) refuseProfile(r *http.Request) string {
	if !s.allowedHost(r.Host) {
		return "Host " + quoteShort(r.Host) + " is not this server's"
	}
	switch site := r.Header.Get("Sec-Fetch-Site"); site {
	case "", "same-origin":
	default:
		return "Sec-Fetch-Site " + quoteShort(site)
	}
	switch mode := r.Header.Get("Sec-Fetch-Mode"); mode {
	case "", "same-origin", "cors":
	default:
		return "Sec-Fetch-Mode " + quoteShort(mode)
	}
	if o := r.Header.Get("Origin"); o != "" {
		if r.TLS != nil {
			if o != "https://"+r.Host {
				return "Origin " + quoteShort(o)
			}
		} else if o != "http://"+r.Host && o != "https://"+r.Host {
			return "Origin " + quoteShort(o)
		}
	}
	return ""
}

func (s *server) profileHandler(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Vary", "Origin, Sec-Fetch-Site, Sec-Fetch-Mode")
	if s.profile == nil {
		http.NotFound(w, r)
		return
	}
	if reason := s.refuseProfile(r); reason != "" {
		writeJSONError(w, http.StatusForbidden, "forbidden", "cross-origin or disallowed host")
		return
	}
	if !s.profile.allowRate() {
		h.Set("Retry-After", "1")
		writeJSONError(w, http.StatusTooManyRequests, "rate_limited", "too many requests")
		return
	}
	tok := r.Header.Get("X-Profile-Token")
	if s.profileToken == "" || subtle.ConstantTimeCompare([]byte(tok), []byte(s.profileToken)) != 1 {
		writeJSONError(w, http.StatusUnauthorized, "unauthorized", "missing or invalid token")
		return
	}

	sub := strings.TrimPrefix(r.URL.Path, "/profile/v1")
	switch {
	case sub == "/status":
		if r.Method != http.MethodGet {
			h.Set("Allow", "GET")
			writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
			return
		}
		s.profile.handleStatus(w, r)
	case sub == "/init":
		if r.Method != http.MethodPost {
			h.Set("Allow", "POST")
			writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
			return
		}
		s.profile.handleInit(w, r)
	case sub == "/lease":
		switch r.Method {
		case http.MethodPost:
			s.profile.handleLease(w, r)
		case http.MethodDelete:
			s.profile.handleReleaseLease(w, r)
		default:
			h.Set("Allow", "POST, DELETE")
			writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		}
	case sub == "/manifest":
		if r.Method != http.MethodGet {
			h.Set("Allow", "GET")
			writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
			return
		}
		s.profile.handleGetManifest(w, r)
	case strings.HasPrefix(sub, "/objects/"):
		blobID := strings.TrimPrefix(sub, "/objects/")
		if !webstore.ValidHexID(blobID) {
			writeJSONError(w, http.StatusBadRequest, "bad_blob_id", "invalid object id")
			return
		}
		switch r.Method {
		case http.MethodGet:
			s.profile.handleGetObject(w, r, blobID)
		case http.MethodPut:
			s.profile.handlePutObject(w, r, blobID)
		default:
			h.Set("Allow", "GET, PUT")
			writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		}
	case sub == "/commit":
		if r.Method != http.MethodPost {
			h.Set("Allow", "POST")
			writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
			return
		}
		s.profile.handleCommit(w, r)
	case sub == "/gc":
		if r.Method != http.MethodPost {
			h.Set("Allow", "POST")
			writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
			return
		}
		s.profile.handleGC(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (ps *profileStore) handleStatus(w http.ResponseWriter, _ *http.Request) {
	ps.mu.Lock()
	now := ps.now()
	resp := map[string]any{
		"initialized": ps.initialized,
		"quotaBytes":  ps.quotaBytes,
		"usedBytes":   ps.usedBytes,
	}
	if ps.initialized {
		m := ps.meta
		resp["meta"] = &m
	}
	if l := ps.activeLeaseLocked(now); l != nil {
		resp["lease"] = map[string]any{
			"held":        true,
			"deviceLabel": l.DeviceLabel,
			"expiresAt":   l.ExpiresAt,
		}
	} else {
		resp["lease"] = map[string]any{"held": false}
	}
	ps.mu.Unlock()
	writeJSON(w, http.StatusOK, resp)
}

func (ps *profileStore) handleInit(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Meta        webstore.Meta     `json:"meta"`
		LeaseID     string            `json:"leaseId"`
		DeviceLabel string            `json:"deviceLabel"`
		ManifestB64 string            `json:"manifestB64"`
		Blobs       map[string]string `json:"blobs"`
	}
	if !decodeJSONBody(w, r, maxCommitBodyBytes, &req) {
		return
	}
	if err := req.Meta.Validate(); err != nil || req.Meta.Seq != 1 {
		writeJSONError(w, http.StatusBadRequest, "bad_meta", "invalid profile metadata")
		return
	}
	if !webstore.ValidHexID(req.LeaseID) {
		writeJSONError(w, http.StatusBadRequest, "bad_lease_id", "invalid lease id")
		return
	}
	manEnv, err := base64.StdEncoding.DecodeString(req.ManifestB64)
	if err != nil || len(manEnv) > maxManifestEnvSize {
		writeJSONError(w, http.StatusBadRequest, "bad_manifest", "invalid manifest encoding or size")
		return
	}
	if seq, err := webstore.ManifestEnvelopeSeq(manEnv); err != nil || seq != 1 {
		writeJSONError(w, http.StatusBadRequest, "bad_manifest", "invalid initial manifest header")
		return
	}
	blobs, addBytes, ok := decodeInlineBlobs(w, req.Blobs)
	if !ok {
		return
	}
	label := webstore.SanitizeDeviceLabel(req.DeviceLabel)

	ps.mu.Lock()
	defer ps.mu.Unlock()
	if ps.initialized {
		writeJSONError(w, http.StatusConflict, "already_initialized", "profile already exists")
		return
	}
	total := int64(len(manEnv)) + addBytes
	if total > ps.quotaBytes {
		writeJSONError(w, http.StatusInsufficientStorage, "quota_exceeded", "profile quota exceeded")
		return
	}
	for id, data := range blobs {
		if err := writeFileAtomicNoDirSync(ps.objectPath(id), data); err != nil {
			writeJSONError(w, http.StatusInternalServerError, "io_error", "failed to write object")
			return
		}
	}
	if len(blobs) > 0 {
		syncDir(ps.objectsDir)
	}
	if err := writeFileAtomicNoDirSync(filepath.Join(ps.dir, "manifest.bin"), manEnv); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "io_error", "failed to write manifest")
		return
	}
	metaJSON, err := json.Marshal(req.Meta)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "io_error", "failed to encode meta")
		return
	}
	if err := writeFileAtomicNoDirSync(filepath.Join(ps.dir, "meta.json"), metaJSON); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "io_error", "failed to write meta")
		return
	}
	now := ps.now().UTC()
	lr := &leaseRecord{
		LeaseID:     req.LeaseID,
		DeviceLabel: label,
		AcquiredAt:  now,
		ExpiresAt:   now.Add(ps.leaseTTL),
	}
	leaseJSON, _ := json.Marshal(lr)
	if err := writeFileAtomicNoDirSync(filepath.Join(ps.dir, "lease.json"), leaseJSON); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "io_error", "failed to write lease")
		return
	}
	syncDir(ps.dir)

	ps.initialized = true
	ps.meta = req.Meta
	ps.lease = lr
	ps.manifestLen = int64(len(manEnv))
	ps.usedBytes = total
	for id, data := range blobs {
		ps.objSizes[id] = int64(len(data))
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"leaseId":    lr.LeaseID,
		"expiresAt":  lr.ExpiresAt,
		"seq":        ps.meta.Seq,
		"quotaBytes": ps.quotaBytes,
		"usedBytes":  ps.usedBytes,
	})
}

func (ps *profileStore) handleLease(w http.ResponseWriter, r *http.Request) {
	var req struct {
		LeaseID     string `json:"leaseId"`
		DeviceLabel string `json:"deviceLabel"`
		Force       bool   `json:"force"`
	}
	if !decodeJSONBody(w, r, 16<<10, &req) {
		return
	}
	if !webstore.ValidHexID(req.LeaseID) {
		writeJSONError(w, http.StatusBadRequest, "bad_lease_id", "invalid lease id")
		return
	}
	label := webstore.SanitizeDeviceLabel(req.DeviceLabel)

	ps.mu.Lock()
	defer ps.mu.Unlock()
	if !ps.initialized {
		writeJSONError(w, http.StatusNotFound, "not_initialized", "profile not initialized")
		return
	}
	now := ps.now().UTC()
	if cur := ps.activeLeaseLocked(now); cur != nil {
		same := subtle.ConstantTimeCompare([]byte(cur.LeaseID), []byte(req.LeaseID)) == 1
		if !same && !req.Force {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":       "lease_held",
				"message":     "profile is currently in use on another device",
				"deviceLabel": cur.DeviceLabel,
				"expiresAt":   cur.ExpiresAt,
			})
			return
		}
		if same && label == "" {
			label = cur.DeviceLabel
		}
	}
	lr := &leaseRecord{
		LeaseID:     req.LeaseID,
		DeviceLabel: label,
		AcquiredAt:  now,
		ExpiresAt:   now.Add(ps.leaseTTL),
	}
	leaseJSON, _ := json.Marshal(lr)
	if err := writeFileAtomic(filepath.Join(ps.dir, "lease.json"), leaseJSON); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "io_error", "failed to persist lease")
		return
	}
	ps.lease = lr
	writeJSON(w, http.StatusOK, map[string]any{
		"leaseId":    lr.LeaseID,
		"expiresAt":  lr.ExpiresAt,
		"seq":        ps.meta.Seq,
		"quotaBytes": ps.quotaBytes,
		"usedBytes":  ps.usedBytes,
	})
}

func (ps *profileStore) handleReleaseLease(w http.ResponseWriter, r *http.Request) {
	leaseID := r.Header.Get("X-Lease-ID")
	ps.mu.Lock()
	defer ps.mu.Unlock()
	now := ps.now().UTC()
	cur := ps.activeLeaseLocked(now)
	if cur == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if !webstore.ValidHexID(leaseID) || subtle.ConstantTimeCompare([]byte(cur.LeaseID), []byte(leaseID)) != 1 {
		writeJSONError(w, http.StatusConflict, "lease_lost", "lease held by another device")
		return
	}
	ps.lease = nil
	_ = writeFileAtomic(filepath.Join(ps.dir, "lease.json"), []byte("{}"))
	w.WriteHeader(http.StatusNoContent)
}

func (ps *profileStore) handleGetManifest(w http.ResponseWriter, _ *http.Request) {
	ps.mu.RLock()
	init := ps.initialized
	path := filepath.Join(ps.dir, "manifest.bin")
	if !init {
		ps.mu.RUnlock()
		writeJSONError(w, http.StatusNotFound, "not_initialized", "profile not initialized")
		return
	}
	data, err := readFileCapped(path, maxManifestEnvSize)
	ps.mu.RUnlock()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "io_error", "failed to read manifest")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (ps *profileStore) handleGetObject(w http.ResponseWriter, _ *http.Request, blobID string) {
	ps.mu.RLock()
	_, exists := ps.objSizes[blobID]
	path := ps.objectPath(blobID)
	if !exists {
		ps.mu.RUnlock()
		writeJSONError(w, http.StatusNotFound, "not_found", "object not found")
		return
	}
	data, err := readFileCapped(path, maxObjectEnvelopeSize)
	ps.mu.RUnlock()
	if errors.Is(err, os.ErrNotExist) {
		writeJSONError(w, http.StatusNotFound, "not_found", "object not found")
		return
	}
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "io_error", "failed to read object")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (ps *profileStore) handlePutObject(w http.ResponseWriter, r *http.Request, blobID string) {
	leaseID := r.Header.Get("X-Lease-ID")
	r.Body = http.MaxBytesReader(w, r.Body, maxObjectEnvelopeSize+1)
	data, err := io.ReadAll(r.Body)
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeJSONError(w, http.StatusRequestEntityTooLarge, "too_large", "object exceeds size limit")
			return
		}
		writeJSONError(w, http.StatusBadRequest, "bad_body", "failed to read body")
		return
	}
	if int64(len(data)) > maxObjectEnvelopeSize {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "too_large", "object exceeds size limit")
		return
	}
	if !webstore.BlobEnvelopeValid(data) {
		writeJSONError(w, http.StatusBadRequest, "bad_blob", "invalid blob envelope")
		return
	}

	ps.mu.Lock()
	defer ps.mu.Unlock()
	if !ps.initialized {
		writeJSONError(w, http.StatusNotFound, "not_initialized", "profile not initialized")
		return
	}
	if !ps.requireLeaseLocked(leaseID, ps.now().UTC()) {
		writeJSONError(w, http.StatusConflict, "lease_lost", "missing, expired or lost lease")
		return
	}
	// Blobs are immutable: refuse overwriting an existing blob ID.
	if _, exists := ps.objSizes[blobID]; exists {
		writeJSONError(w, http.StatusConflict, "blob_exists", "object already exists")
		return
	}
	if len(ps.objSizes) >= webstore.MaxObjects {
		writeJSONError(w, http.StatusInsufficientStorage, "quota_exceeded", "object count limit reached")
		return
	}
	projected := ps.usedBytes + int64(len(data))
	if projected > ps.quotaBytes {
		writeJSONError(w, http.StatusInsufficientStorage, "quota_exceeded", "profile quota exceeded")
		return
	}
	if err := writeFileAtomic(ps.objectPath(blobID), data); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "io_error", "failed to write object")
		return
	}
	ps.objSizes[blobID] = int64(len(data))
	ps.usedBytes = projected
	w.WriteHeader(http.StatusCreated)
}

func (ps *profileStore) handleCommit(w http.ResponseWriter, r *http.Request) {
	leaseID := r.Header.Get("X-Lease-ID")
	var req struct {
		ExpectedSeq uint64            `json:"expectedSeq"`
		NewSeq      uint64            `json:"newSeq"`
		ManifestB64 string            `json:"manifestB64"`
		Blobs       map[string]string `json:"blobs"`
		Uploaded    []string          `json:"uploaded"`
		DeleteBlobs []string          `json:"deleteBlobs"`
	}
	if !decodeJSONBody(w, r, maxCommitBodyBytes, &req) {
		return
	}
	manEnv, err := base64.StdEncoding.DecodeString(req.ManifestB64)
	if err != nil || len(manEnv) > maxManifestEnvSize {
		writeJSONError(w, http.StatusBadRequest, "bad_manifest", "invalid manifest encoding or size")
		return
	}
	hdrSeq, err := webstore.ManifestEnvelopeSeq(manEnv)
	if err != nil || hdrSeq != req.NewSeq {
		writeJSONError(w, http.StatusBadRequest, "bad_manifest", "manifest header seq mismatch")
		return
	}
	blobs, _, ok := decodeInlineBlobs(w, req.Blobs)
	if !ok {
		return
	}
	if len(req.Uploaded) > webstore.MaxObjects || len(req.DeleteBlobs) > webstore.MaxObjects {
		writeJSONError(w, http.StatusBadRequest, "bad_delete_list", "too many delete entries")
		return
	}
	delSet := make(map[string]bool, len(req.DeleteBlobs))
	for _, id := range req.DeleteBlobs {
		if !webstore.ValidHexID(id) {
			writeJSONError(w, http.StatusBadRequest, "bad_delete_list", "invalid blob id in deleteBlobs")
			return
		}
		if _, creating := blobs[id]; creating {
			writeJSONError(w, http.StatusBadRequest, "bad_delete_list", "blob id cannot be both added and deleted")
			return
		}
		delSet[id] = true
	}

	ps.mu.Lock()
	defer ps.mu.Unlock()
	if !ps.initialized {
		writeJSONError(w, http.StatusNotFound, "not_initialized", "profile not initialized")
		return
	}
	now := ps.now().UTC()
	if !ps.requireLeaseLocked(leaseID, now) {
		writeJSONError(w, http.StatusConflict, "lease_lost", "missing, expired or lost lease")
		return
	}
	if ps.meta.Seq == math.MaxUint64 || req.ExpectedSeq != ps.meta.Seq || req.NewSeq != ps.meta.Seq+1 {
		writeJSONError(w, http.StatusConflict, "seq_conflict", "manifest sequence conflict")
		return
	}

	// A delayed commit must never publish references collected by a retry.
	for _, id := range req.Uploaded {
		if _, ok := ps.objSizes[id]; !ok || delSet[id] {
			writeJSONError(w, http.StatusConflict, "seq_conflict", "staged object missing")
			return
		}
	}
	// Recovery permits a one-revision gap. Repair it before advancing again.
	if ps.metadataPending {
		data, _ := json.Marshal(ps.meta)
		if err := writeFileAtomic(filepath.Join(ps.dir, "meta.json"), data); err != nil {
			writeJSONError(w, http.StatusInternalServerError, "io_error", "failed to repair meta")
			return
		}
		ps.metadataPending = false
	}
	// Refuse overwriting immutable existing blobs and compute projected quota.
	projected := ps.usedBytes - ps.manifestLen + int64(len(manEnv))
	projCount := len(ps.objSizes)
	for id, data := range blobs {
		if _, exists := ps.objSizes[id]; exists {
			writeJSONError(w, http.StatusConflict, "blob_exists", "inline object already exists")
			return
		}
		projected += int64(len(data))
		projCount++
	}
	for id := range delSet {
		if old, exists := ps.objSizes[id]; exists {
			projected -= old
			projCount--
		}
	}
	if projected > ps.quotaBytes || projCount > webstore.MaxObjects {
		writeJSONError(w, http.StatusInsufficientStorage, "quota_exceeded", "profile quota exceeded")
		return
	}

	// Crash-safe commit:
	// 1. Write new inline blobs atomically + sync objects dir.
	for id, data := range blobs {
		if err := writeFileAtomicNoDirSync(ps.objectPath(id), data); err != nil {
			writeJSONError(w, http.StatusInternalServerError, "io_error", "failed to write object")
			return
		}
	}
	if len(blobs) > 0 {
		syncDir(ps.objectsDir)
	}
	// 2. Atomically replace manifest.bin, then meta.json and renewed lease.json.
	if err := writeFileAtomicNoDirSync(filepath.Join(ps.dir, "manifest.bin"), manEnv); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "io_error", "failed to write manifest")
		return
	}
	nextMeta := ps.meta
	nextMeta.Seq = req.NewSeq
	metaJSON, _ := json.Marshal(nextMeta)
	// Manifest replacement is the commit point. GC and lease checks must
	// see its revision even if a subsequent metadata write fails.
	syncDir(ps.dir)
	metaErr := writeFileAtomicNoDirSync(filepath.Join(ps.dir, "meta.json"), metaJSON)
	ps.metadataPending = metaErr != nil
	nextLease := *ps.lease
	nextLease.ExpiresAt = now.Add(ps.leaseTTL)
	leaseJSON, _ := json.Marshal(&nextLease)
	leaseErr := writeFileAtomicNoDirSync(filepath.Join(ps.dir, "lease.json"), leaseJSON)
	syncDir(ps.dir)

	// 3. Commit is durable: update in-memory state and delete superseded blobs.
	ps.meta = nextMeta
	ps.lease = &nextLease
	ps.manifestLen = int64(len(manEnv))
	for id, data := range blobs {
		ps.objSizes[id] = int64(len(data))
	}
	for id := range delSet {
		if _, exists := ps.objSizes[id]; exists {
			_ = os.Remove(ps.objectPath(id))
			delete(ps.objSizes, id)
		}
	}
	ps.usedBytes = projected
	if metaErr != nil || leaseErr != nil {
		writeJSONError(w, http.StatusInternalServerError, "io_error", "failed to persist metadata")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"seq":        ps.meta.Seq,
		"expiresAt":  ps.lease.ExpiresAt,
		"quotaBytes": ps.quotaBytes,
		"usedBytes":  ps.usedBytes,
	})
}

func (ps *profileStore) handleGC(w http.ResponseWriter, r *http.Request) {
	leaseID := r.Header.Get("X-Lease-ID")
	var req struct {
		ExpectedSeq uint64   `json:"expectedSeq"`
		KeepBlobs   []string `json:"keepBlobs"`
	}
	if !decodeJSONBody(w, r, 512<<10, &req) {
		return
	}
	if len(req.KeepBlobs) > webstore.MaxObjects {
		writeJSONError(w, http.StatusBadRequest, "bad_gc_list", "too many keep entries")
		return
	}
	keep := make(map[string]bool, len(req.KeepBlobs))
	for _, id := range req.KeepBlobs {
		if !webstore.ValidHexID(id) {
			writeJSONError(w, http.StatusBadRequest, "bad_gc_list", "invalid blob id in keepBlobs")
			return
		}
		keep[id] = true
	}

	ps.mu.Lock()
	defer ps.mu.Unlock()
	if !ps.initialized {
		writeJSONError(w, http.StatusNotFound, "not_initialized", "profile not initialized")
		return
	}
	if !ps.requireLeaseLocked(leaseID, ps.now().UTC()) {
		writeJSONError(w, http.StatusConflict, "lease_lost", "missing, expired or lost lease")
		return
	}
	if ps.meta.Seq != req.ExpectedSeq {
		writeJSONError(w, http.StatusConflict, "seq_conflict", "manifest sequence conflict")
		return
	}
	deleted := 0
	for id, sz := range ps.objSizes {
		if !keep[id] {
			if err := os.Remove(ps.objectPath(id)); err != nil && !errors.Is(err, os.ErrNotExist) {
				writeJSONError(w, http.StatusInternalServerError, "io_error", "failed to collect object")
				return
			}
			delete(ps.objSizes, id)
			ps.usedBytes -= sz
			deleted++
		}
	}
	if ps.usedBytes < ps.manifestLen {
		ps.usedBytes = ps.manifestLen
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted":    deleted,
		"quotaBytes": ps.quotaBytes,
		"usedBytes":  ps.usedBytes,
	})
}

func (ps *profileStore) objectPath(blobID string) string {
	return filepath.Join(ps.objectsDir, blobID+".bin")
}

func decodeInlineBlobs(w http.ResponseWriter, raw map[string]string) (map[string][]byte, int64, bool) {
	if len(raw) > webstore.MaxObjects {
		writeJSONError(w, http.StatusBadRequest, "too_many_blobs", "too many inline blobs")
		return nil, 0, false
	}
	out := make(map[string][]byte, len(raw))
	var total int64
	for id, b64 := range raw {
		if !webstore.ValidHexID(id) {
			writeJSONError(w, http.StatusBadRequest, "bad_blob_id", "invalid inline blob id")
			return nil, 0, false
		}
		b, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "bad_blob", "invalid base64 blob")
			return nil, 0, false
		}
		if int64(len(b)) > maxObjectEnvelopeSize {
			writeJSONError(w, http.StatusRequestEntityTooLarge, "too_large", "inline blob exceeds size limit")
			return nil, 0, false
		}
		if !webstore.BlobEnvelopeValid(b) {
			writeJSONError(w, http.StatusBadRequest, "bad_blob", "invalid inline blob envelope")
			return nil, 0, false
		}
		out[id] = b
		total += int64(len(b))
	}
	return out, total, true
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, limit int64, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeJSONError(w, http.StatusRequestEntityTooLarge, "too_large", "request body too large")
			return false
		}
		writeJSONError(w, http.StatusBadRequest, "bad_json", "malformed JSON request")
		return false
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		writeJSONError(w, http.StatusBadRequest, "bad_json", "trailing data in JSON request")
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeJSONError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]string{"error": code, "message": msg})
}

// writeFileAtomic writes data via temp file, fsync, rename and dir fsync.
func writeFileAtomic(path string, data []byte) error {
	if err := writeFileAtomicNoDirSync(path, data); err != nil {
		return err
	}
	syncDir(filepath.Dir(path))
	return nil
}

func writeFileAtomicNoDirSync(path string, data []byte) error {
	dir := filepath.Dir(path)
	var rnd [8]byte
	_, _ = rand.Read(rnd[:])
	tmp := filepath.Join(dir, "."+filepath.Base(path)+".tmp-"+hex.EncodeToString(rnd[:]))
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
}
