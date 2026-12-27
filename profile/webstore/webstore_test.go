package webstore

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	testToken = "test-profile-token-secret"
	testPass  = "correct horse battery staple"
	testIter  = MinIterations // 600,000 (OWASP 2023 baseline)
)

func testMeta(t *testing.T) Meta {
	t.Helper()
	pid, err := randomHexID()
	if err != nil {
		t.Fatal(err)
	}
	salt, err := randomBytes(SaltBytes)
	if err != nil {
		t.Fatal(err)
	}
	return Meta{
		Version:   FormatVersion,
		ProfileID: pid,
		KDFAlg:    KDFPBKDF2SHA256,
		KDFIter:   testIter,
		Salt:      salt,
		Seq:       1,
		CreatedAt: time.Now().UTC().Truncate(time.Second),
	}
}

func TestCryptoRoundTripPaddingAndNFC(t *testing.T) {
	if err := ValidatePassphrase("short"); !errors.Is(err, ErrWeakPassphrase) {
		t.Fatalf("ValidatePassphrase(short) = %v, want ErrWeakPassphrase", err)
	}
	if err := ValidatePassphrase("   12345678901   "); !errors.Is(err, ErrWeakPassphrase) {
		t.Fatalf("ValidatePassphrase(trimmed<12) = %v, want ErrWeakPassphrase", err)
	}
	if err := ValidatePassphrase("caf\u00e9-passphrase"); err != nil {
		t.Fatalf("ValidatePassphrase valid: %v", err)
	}

	// KDF bounds: reject downgrade below MinIterations and Wasm-DoS above MaxIterations.
	meta := testMeta(t)
	lowIter := meta
	lowIter.KDFIter = MinIterations - 1
	if _, err := DeriveKeys(testPass, lowIter); err == nil {
		t.Fatal("DeriveKeys accepted kdfIter < MinIterations")
	}
	highIter := meta
	highIter.KDFIter = MaxIterations + 1
	if _, err := DeriveKeys(testPass, highIter); err == nil {
		t.Fatal("DeriveKeys accepted kdfIter > MaxIterations")
	}

	// NFC ("é" = U+00E9) and NFD ("e" + U+0301) must derive identical keys.
	kNFC, err := DeriveKeys("caf\u00e9-passphrase", meta)
	if err != nil {
		t.Fatalf("DeriveKeys NFC: %v", err)
	}
	defer kNFC.Zero()
	kNFD, err := DeriveKeys("cafe\u0301-passphrase", meta)
	if err != nil {
		t.Fatalf("DeriveKeys NFD: %v", err)
	}
	defer kNFD.Zero()

	// Bucket padding: small plaintexts of different lengths produce identical ciphertext lengths.
	blobA, _ := randomHexID()
	blobB, _ := randomHexID()
	envA, err := EncryptBlob(kNFC, meta.ProfileID, blobA, "prefs.json", 1, []byte(`{"a":1}`))
	if err != nil {
		t.Fatalf("EncryptBlob A: %v", err)
	}
	envB, err := EncryptBlob(kNFC, meta.ProfileID, blobB, "cookies.json", 1, bytes.Repeat([]byte("x"), 500))
	if err != nil {
		t.Fatalf("EncryptBlob B: %v", err)
	}
	if len(envA) != len(envB) {
		t.Fatalf("bucket padding failed: len(envA)=%d != len(envB)=%d", len(envA), len(envB))
	}
	wantEnvLen := blobHeaderSize + BlobPadMin + gcmTagSize
	if len(envA) != wantEnvLen {
		t.Fatalf("len(envA)=%d, want %d", len(envA), wantEnvLen)
	}

	got, err := DecryptBlob(kNFD, meta.ProfileID, blobA, "prefs.json", 1, envA)
	if err != nil {
		t.Fatalf("DecryptBlob with NFD key: %v", err)
	}
	if string(got) != `{"a":1}` {
		t.Fatalf("DecryptBlob = %q, want %q", got, `{"a":1}`)
	}

	// Empty plaintext round-trips as non-nil empty slice.
	blobEmpty, _ := randomHexID()
	envEmpty, err := EncryptBlob(kNFC, meta.ProfileID, blobEmpty, "empty.bin", 1, []byte{})
	if err != nil {
		t.Fatalf("EncryptBlob empty: %v", err)
	}
	gotEmpty, err := DecryptBlob(kNFC, meta.ProfileID, blobEmpty, "empty.bin", 1, envEmpty)
	if err != nil || gotEmpty == nil || len(gotEmpty) != 0 {
		t.Fatalf("DecryptBlob empty = %#v, %v; want non-nil empty slice", gotEmpty, err)
	}

	// Manifest padding + per-commit key derivation (two encryptions at same seq produce distinct commitSalts and ciphertexts).
	man := &Manifest{
		Version:   FormatVersion,
		ProfileID: meta.ProfileID,
		Seq:       1,
		UpdatedAt: time.Now().UTC().Unix(),
		Entries: map[string]Entry{
			"prefs.json": {BlobID: blobA, Version: 1, Size: 7, SHA256: sha256Hex(envA)},
		},
	}
	manEnv1, err := EncryptManifest(kNFC, meta, man)
	if err != nil {
		t.Fatalf("EncryptManifest 1: %v", err)
	}
	manEnv2, err := EncryptManifest(kNFC, meta, man)
	if err != nil {
		t.Fatalf("EncryptManifest 2: %v", err)
	}
	if bytes.Equal(manEnv1[18:34], manEnv2[18:34]) {
		t.Fatal("EncryptManifest reused commitSalt across calls")
	}
	if bytes.Equal(manEnv1[34:46], manEnv2[34:46]) {
		t.Fatal("EncryptManifest reused nonce across calls")
	}
	if len(manEnv1) != manifestHeaderSize+ManifestPadMod+gcmTagSize {
		t.Fatalf("manifest padded len = %d, want %d", len(manEnv1), manifestHeaderSize+ManifestPadMod+gcmTagSize)
	}
	gotMan, err := DecryptManifest(kNFD, meta, manEnv1)
	if err != nil {
		t.Fatalf("DecryptManifest: %v", err)
	}
	if gotMan.Seq != 1 || gotMan.Entries["prefs.json"].BlobID != blobA {
		t.Fatalf("gotMan = %+v", gotMan)
	}

	// Wrong passphrase fails manifest decryption cleanly.
	kWrong, err := DeriveKeys("wrong-passphrase-1234", meta)
	if err != nil {
		t.Fatalf("DeriveKeys wrong: %v", err)
	}
	defer kWrong.Zero()
	if _, err := DecryptManifest(kWrong, meta, manEnv1); !errors.Is(err, ErrWrongPassphrase) {
		t.Fatalf("DecryptManifest wrong pass = %v, want ErrWrongPassphrase", err)
	}

	// Zero clears keys and prevents further use.
	kNFC.Zero()
	if kNFC.VaultKey() != nil {
		t.Fatal("VaultKey non-nil after Zero")
	}
	if _, err := EncryptBlob(kNFC, meta.ProfileID, blobA, "prefs.json", 2, []byte("x")); !errors.Is(err, ErrClosed) {
		t.Fatalf("EncryptBlob after Zero = %v, want ErrClosed", err)
	}
}

func TestCryptoTamperSwapAliasAndCommitSalt(t *testing.T) {
	meta := testMeta(t)
	keys, err := DeriveKeys(testPass, meta)
	if err != nil {
		t.Fatal(err)
	}
	defer keys.Zero()

	blobID, _ := randomHexID()
	otherBlobID, _ := randomHexID()
	otherProfileID, _ := randomHexID()
	env, err := EncryptBlob(keys, meta.ProfileID, blobID, "prefs.json", 3, []byte("secret-prefs"))
	if err != nil {
		t.Fatal(err)
	}

	// 1. Bit flip in ciphertext fails.
	badCT := bytes.Clone(env)
	badCT[len(badCT)-1] ^= 0x01
	if _, err := DecryptBlob(keys, meta.ProfileID, blobID, "prefs.json", 3, badCT); !errors.Is(err, ErrTampered) {
		t.Errorf("ciphertext flip = %v, want ErrTampered", err)
	}
	// 2. Bit flip in nonce fails.
	badNonce := bytes.Clone(env)
	badNonce[10] ^= 0x80
	if _, err := DecryptBlob(keys, meta.ProfileID, blobID, "prefs.json", 3, badNonce); !errors.Is(err, ErrTampered) {
		t.Errorf("nonce flip = %v, want ErrTampered", err)
	}
	// 3. Object swap (wrong logicalName) fails.
	if _, err := DecryptBlob(keys, meta.ProfileID, blobID, "cookies.json", 3, env); !errors.Is(err, ErrTampered) {
		t.Errorf("object swap = %v, want ErrTampered", err)
	}
	// 4. Per-object version rollback fails.
	if _, err := DecryptBlob(keys, meta.ProfileID, blobID, "prefs.json", 2, env); !errors.Is(err, ErrTampered) {
		t.Errorf("version rollback = %v, want ErrTampered", err)
	}
	// 5. BlobID mismatch fails (derives different per-blob key + AAD).
	if _, err := DecryptBlob(keys, meta.ProfileID, otherBlobID, "prefs.json", 3, env); !errors.Is(err, ErrTampered) {
		t.Errorf("blobID mismatch = %v, want ErrTampered", err)
	}
	// 6. Cross-profile transplant fails.
	if _, err := DecryptBlob(keys, otherProfileID, blobID, "prefs.json", 3, env); !errors.Is(err, ErrTampered) {
		t.Errorf("cross-profile transplant = %v, want ErrTampered", err)
	}
	// 7. Truncated / garbage inputs never panic.
	for _, junk := range [][]byte{nil, {}, []byte("OMWPBLOB"), make([]byte, 30)} {
		if _, err := DecryptBlob(keys, meta.ProfileID, blobID, "prefs.json", 3, junk); !errors.Is(err, ErrTampered) {
			t.Errorf("junk(%d) = %v, want ErrTampered", len(junk), err)
		}
	}

	// Manifest AAD binds seq, commitSalt, salt and kdfIter.
	man := &Manifest{Version: FormatVersion, ProfileID: meta.ProfileID, Seq: 5, Entries: map[string]Entry{}}
	manEnv, err := EncryptManifest(keys, meta, man)
	if err != nil {
		t.Fatal(err)
	}
	tamperedSeq := bytes.Clone(manEnv)
	binary.BigEndian.PutUint64(tamperedSeq[10:18], 4)
	if _, err := DecryptManifest(keys, meta, tamperedSeq); !errors.Is(err, ErrWrongPassphrase) {
		t.Errorf("manifest header seq tamper = %v, want ErrWrongPassphrase", err)
	}
	tamperedCommitSalt := bytes.Clone(manEnv)
	tamperedCommitSalt[18] ^= 0x01
	if _, err := DecryptManifest(keys, meta, tamperedCommitSalt); !errors.Is(err, ErrWrongPassphrase) {
		t.Errorf("manifest commitSalt tamper = %v, want ErrWrongPassphrase", err)
	}
	badIterMeta := meta
	badIterMeta.KDFIter = testIter + 1
	if _, err := DecryptManifest(keys, badIterMeta, manEnv); !errors.Is(err, ErrWrongPassphrase) {
		t.Errorf("manifest kdfIter tamper = %v, want ErrWrongPassphrase", err)
	}
	badSaltMeta := meta
	badSaltMeta.Salt = bytes.Clone(meta.Salt)
	badSaltMeta.Salt[0] ^= 0xff
	if _, err := DecryptManifest(keys, badSaltMeta, manEnv); !errors.Is(err, ErrWrongPassphrase) {
		t.Errorf("manifest salt tamper = %v, want ErrWrongPassphrase", err)
	}

	// Manifest with aliased BlobIDs across two logical keys must be rejected.
	dupMan := &Manifest{
		Version:   FormatVersion,
		ProfileID: meta.ProfileID,
		Seq:       6,
		Entries: map[string]Entry{
			"a.json": {BlobID: blobID, Version: 1, Size: 12, SHA256: sha256Hex(env)},
			"b.json": {BlobID: blobID, Version: 1, Size: 12, SHA256: sha256Hex(env)},
		},
	}
	dupEnv, err := EncryptManifest(keys, meta, dupMan)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecryptManifest(keys, meta, dupEnv); !errors.Is(err, ErrTampered) {
		t.Fatalf("DecryptManifest aliased BlobIDs = %v, want ErrTampered", err)
	}
}

// fakeServer is an in-memory /profile/v1 server for testing Store
// behavior including fault injection (outages, tampering, rollbacks,
// dropped commit responses, redirects, lease expiry, quota, GC).
type fakeServer struct {
	mu          sync.Mutex
	token       string
	quotaBytes  int64
	leaseTTL    time.Duration
	now         time.Time
	initialized bool
	meta        Meta
	manifest    []byte
	blobs       map[string][]byte
	leaseID     string
	leaseLabel  string
	leaseExp    time.Time

	offline          atomic.Bool
	rejectCommit     atomic.Bool
	dropCommitReply  atomic.Bool // commit succeeds on server, then returns 503
	redirectTo       string
	manifestOverride []byte // if non-nil, returned by GET /manifest to simulate rollback
	srv              *httptest.Server
}

func newFakeServer(t *testing.T, quota int64, ttl time.Duration) *fakeServer {
	t.Helper()
	fs := &fakeServer{
		token:      testToken,
		quotaBytes: quota,
		leaseTTL:   ttl,
		now:        time.Now().UTC(),
		blobs:      map[string][]byte{},
	}
	fs.srv = httptest.NewServer(http.HandlerFunc(fs.serveHTTP))
	t.Cleanup(fs.srv.Close)
	return fs
}

func (f *fakeServer) url() string { return f.srv.URL + "/profile/v1" }

func (f *fakeServer) advance(d time.Duration) {
	f.mu.Lock()
	f.now = f.now.Add(d)
	f.mu.Unlock()
}

func (f *fakeServer) usedLocked() int64 {
	n := int64(len(f.manifest))
	for _, b := range f.blobs {
		n += int64(len(b))
	}
	return n
}

func (f *fakeServer) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if f.offline.Load() {
		http.Error(w, "offline", http.StatusServiceUnavailable)
		return
	}
	f.mu.Lock()
	redir := f.redirectTo
	f.mu.Unlock()
	if redir != "" {
		http.Redirect(w, r, redir, http.StatusFound)
		return
	}
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Profile-Token")), []byte(f.token)) != 1 {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	sub := strings.TrimPrefix(r.URL.Path, "/profile/v1")
	f.mu.Lock()
	defer f.mu.Unlock()

	switch {
	case sub == "/status" && r.Method == http.MethodGet:
		resp := statusResp{Initialized: f.initialized, QuotaBytes: f.quotaBytes, UsedBytes: f.usedLocked()}
		if f.initialized {
			m := f.meta
			resp.Meta = &m
		}
		if f.leaseID != "" && f.now.Before(f.leaseExp) {
			resp.Lease = &leaseInfo{Held: true, DeviceLabel: f.leaseLabel, ExpiresAt: f.leaseExp}
		} else {
			resp.Lease = &leaseInfo{Held: false}
		}
		_ = json.NewEncoder(w).Encode(resp)

	case sub == "/init" && r.Method == http.MethodPost:
		if f.initialized {
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(errResp{Error: "already_initialized"})
			return
		}
		var req initReq
		_ = json.NewDecoder(r.Body).Decode(&req)
		man, _ := base64.StdEncoding.DecodeString(req.ManifestB64)
		f.initialized = true
		f.meta = req.Meta
		f.manifest = man
		f.leaseID = req.LeaseID
		f.leaseLabel = req.DeviceLabel
		f.leaseExp = f.now.Add(f.leaseTTL)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(leaseResp{
			LeaseID: f.leaseID, ExpiresAt: f.leaseExp, Seq: f.meta.Seq,
			QuotaBytes: f.quotaBytes, UsedBytes: f.usedLocked(),
		})

	case sub == "/lease" && r.Method == http.MethodPost:
		var req leaseReq
		_ = json.NewDecoder(r.Body).Decode(&req)
		if f.leaseID != "" && f.now.Before(f.leaseExp) && f.leaseID != req.LeaseID && !req.Force {
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(errResp{Error: "lease_held", DeviceLabel: f.leaseLabel, ExpiresAt: f.leaseExp})
			return
		}
		f.leaseID = req.LeaseID
		if req.DeviceLabel != "" {
			f.leaseLabel = req.DeviceLabel
		}
		f.leaseExp = f.now.Add(f.leaseTTL)
		_ = json.NewEncoder(w).Encode(leaseResp{
			LeaseID: f.leaseID, ExpiresAt: f.leaseExp, Seq: f.meta.Seq,
			QuotaBytes: f.quotaBytes, UsedBytes: f.usedLocked(),
		})

	case sub == "/lease" && r.Method == http.MethodDelete:
		if r.Header.Get("X-Lease-ID") == f.leaseID {
			f.leaseID = ""
		}
		w.WriteHeader(http.StatusNoContent)

	case sub == "/manifest" && r.Method == http.MethodGet:
		if f.manifestOverride != nil {
			_, _ = w.Write(f.manifestOverride)
			return
		}
		_, _ = w.Write(f.manifest)

	case strings.HasPrefix(sub, "/objects/") && r.Method == http.MethodGet:
		id := strings.TrimPrefix(sub, "/objects/")
		b, ok := f.blobs[id]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write(b)

	case strings.HasPrefix(sub, "/objects/") && r.Method == http.MethodPut:
		if r.Header.Get("X-Lease-ID") != f.leaseID || !f.now.Before(f.leaseExp) {
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(errResp{Error: "lease_lost"})
			return
		}
		id := strings.TrimPrefix(sub, "/objects/")
		b, _ := io.ReadAll(r.Body)
		if f.usedLocked()+int64(len(b)) > f.quotaBytes {
			w.WriteHeader(http.StatusInsufficientStorage)
			_ = json.NewEncoder(w).Encode(errResp{Error: "quota_exceeded"})
			return
		}
		f.blobs[id] = b
		w.WriteHeader(http.StatusCreated)

	case sub == "/commit" && r.Method == http.MethodPost:
		if r.Header.Get("X-Lease-ID") != f.leaseID || !f.now.Before(f.leaseExp) {
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(errResp{Error: "lease_lost"})
			return
		}
		if f.rejectCommit.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if r.ContentLength > 12<<20 {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		var req commitReq
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.ExpectedSeq != f.meta.Seq || req.NewSeq != f.meta.Seq+1 {
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(errResp{Error: "seq_conflict"})
			return
		}
		man, _ := base64.StdEncoding.DecodeString(req.ManifestB64)
		proj := f.usedLocked() - int64(len(f.manifest)) + int64(len(man))
		decoded := map[string][]byte{}
		for id, b64 := range req.Blobs {
			b, _ := base64.StdEncoding.DecodeString(b64)
			decoded[id] = b
			proj += int64(len(b))
		}
		for _, id := range req.DeleteBlobs {
			proj -= int64(len(f.blobs[id]))
		}
		if proj > f.quotaBytes {
			w.WriteHeader(http.StatusInsufficientStorage)
			_ = json.NewEncoder(w).Encode(errResp{Error: "quota_exceeded"})
			return
		}
		for id, b := range decoded {
			f.blobs[id] = b
		}
		f.manifest = man
		f.meta.Seq = req.NewSeq
		f.leaseExp = f.now.Add(f.leaseTTL)
		for _, id := range req.DeleteBlobs {
			delete(f.blobs, id)
		}
		if f.dropCommitReply.Swap(false) {
			http.Error(w, "dropped reply", http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(commitResp{
			Seq: f.meta.Seq, ExpiresAt: f.leaseExp,
			QuotaBytes: f.quotaBytes, UsedBytes: f.usedLocked(),
		})

	case sub == "/gc" && r.Method == http.MethodPost:
		if r.Header.Get("X-Lease-ID") != f.leaseID || !f.now.Before(f.leaseExp) {
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(errResp{Error: "lease_lost"})
			return
		}
		var req gcReq
		_ = json.NewDecoder(r.Body).Decode(&req)
		keep := make(map[string]bool, len(req.KeepBlobs))
		for _, id := range req.KeepBlobs {
			keep[id] = true
		}
		deleted := 0
		for id := range f.blobs {
			if !keep[id] {
				delete(f.blobs, id)
				deleted++
			}
		}
		_ = json.NewEncoder(w).Encode(gcResp{
			Deleted: deleted, QuotaBytes: f.quotaBytes, UsedBytes: f.usedLocked(),
		})
	}
}

func TestWrongPassphraseNeverEvictsActiveLease(t *testing.T) {
	fs := newFakeServer(t, 4<<20, 60*time.Second)
	ctx := context.Background()

	s1, err := OpenOrCreate(ctx, Options{
		BaseURL: fs.url(), Token: testToken, Passphrase: testPass,
		DeviceLabel: "iPad Safari", Iterations: testIter, SaveDelay: time.Hour,
	})
	if err != nil {
		t.Fatalf("s1 OpenOrCreate: %v", err)
	}
	defer s1.Close()

	// Attacker/typo tries ForceTakeover with WRONG passphrase: must fail
	// with ErrWrongPassphrase and MUST NOT evict s1's lease!
	_, err = Open(ctx, Options{
		BaseURL: fs.url(), Token: testToken, Passphrase: "totally wrong passphrase",
		DeviceLabel: "Attacker", ForceTakeover: true,
	})
	if !errors.Is(err, ErrWrongPassphrase) {
		t.Fatalf("wrong passphrase ForceTakeover = %v, want ErrWrongPassphrase", err)
	}

	// Prove s1 still owns the lease and can commit cleanly.
	if err := s1.Put("prefs.json", []byte(`{"ok":true}`)); err != nil {
		t.Fatal(err)
	}
	if err := s1.Flush(); err != nil {
		t.Fatalf("s1 Flush after failed attacker ForceTakeover failed: %v", err)
	}
}

func TestRollbackDetectionAndManifestMetaMismatch(t *testing.T) {
	fs := newFakeServer(t, 4<<20, 60*time.Second)
	ctx := context.Background()

	s, err := OpenOrCreate(ctx, Options{
		BaseURL: fs.url(), Token: testToken, Passphrase: testPass,
		Iterations: testIter, SaveDelay: time.Hour,
	})
	if err != nil {
		t.Fatalf("OpenOrCreate: %v", err)
	}
	_ = s.Put("prefs.json", []byte(`{"theme":"dark"}`))
	if err := s.Flush(); err != nil {
		t.Fatalf("Flush 1: %v", err)
	}
	fs.mu.Lock()
	oldMeta := fs.meta
	oldManifest := bytes.Clone(fs.manifest)
	fs.mu.Unlock()

	_ = s.Put("prefs.json", []byte(`{"theme":"light"}`))
	if err := s.Flush(); err != nil {
		t.Fatalf("Flush 2: %v", err)
	}
	seq3 := s.Seq()
	_ = s.Close()

	// Case 1: Hostile server reports meta.Seq=3 in /status but serves old manifest (seq=2).
	fs.mu.Lock()
	fs.manifestOverride = oldManifest
	fs.mu.Unlock()
	if _, err := Open(ctx, Options{BaseURL: fs.url(), Token: testToken, Passphrase: testPass}); !errors.Is(err, ErrRollback) {
		t.Fatalf("Open with stale manifest vs meta.Seq = %v, want ErrRollback", err)
	}
	fs.mu.Lock()
	fs.manifestOverride = nil
	fs.mu.Unlock()

	// Case 2: Whole-server rollback to seq 2 when caller enforces MinSeq=3.
	fs.mu.Lock()
	curMeta := fs.meta
	curManifest := bytes.Clone(fs.manifest)
	fs.meta = oldMeta
	fs.manifest = oldManifest
	fs.mu.Unlock()

	if _, err := Open(ctx, Options{
		BaseURL: fs.url(), Token: testToken, Passphrase: testPass, MinSeq: seq3,
	}); !errors.Is(err, ErrRollback) {
		t.Fatalf("Open on rolled-back server = %v, want ErrRollback", err)
	}

	// Case 3: Restore seq 3, corrupt blob -> Get returns ErrTampered.
	fs.mu.Lock()
	fs.meta = curMeta
	fs.manifest = curManifest
	for id, b := range fs.blobs {
		b[len(b)-1] ^= 0xff
		fs.blobs[id] = b
	}
	fs.mu.Unlock()

	s2, err := Open(ctx, Options{BaseURL: fs.url(), Token: testToken, Passphrase: testPass, MinSeq: seq3})
	if err != nil {
		t.Fatalf("Open seq 3: %v", err)
	}
	defer s2.Close()
	if _, err := s2.Get("prefs.json"); !errors.Is(err, ErrTampered) {
		t.Fatalf("Get tampered blob = %v, want ErrTampered", err)
	}
}

func TestDroppedCommitResponseRecoversCleanly(t *testing.T) {
	fs := newFakeServer(t, 4<<20, 60*time.Second)
	ctx := context.Background()

	s, err := OpenOrCreate(ctx, Options{
		BaseURL: fs.url(), Token: testToken, Passphrase: testPass,
		Iterations: testIter, SaveDelay: time.Hour, RetryBase: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// Server commits seq 2 to disk, then drops the HTTP reply with 503.
	fs.dropCommitReply.Store(true)
	_ = s.Put("prefs.json", []byte(`{"step":1}`))
	if err := s.Flush(); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("first Flush with dropped reply = %v, want ErrUnreachable", err)
	}
	if s.Status().State != StateOffline {
		t.Fatalf("state = %v, want StateOffline", s.Status().State)
	}

	// User makes another edit while offline, then reconnects and flushes.
	// Store must recognize seq 2 was its own commit and advance to seq 3 cleanly!
	_ = s.Put("bookmarks.json", []byte(`{"step":2}`))
	if err := s.Flush(); err != nil {
		t.Fatalf("recovery Flush after dropped reply failed: %v", err)
	}
	if s.Status().State != StateSynced || s.Seq() != 3 {
		t.Fatalf("post-recovery status=%+v, want StateSynced seq=3", s.Status())
	}
}

func TestHostileServerRedirectsAndDirtyLabel(t *testing.T) {
	fs := newFakeServer(t, 4<<20, 60*time.Second)
	ctx := context.Background()

	// Hostile server attempts a 302 redirect to steal X-Profile-Token.
	fs.mu.Lock()
	fs.redirectTo = "http://evil.invalid/steal"
	fs.mu.Unlock()
	if _, err := Inspect(ctx, fs.url(), testToken, nil); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("Inspect on 302 redirect = %v, want ErrUnauthorized", err)
	}
	fs.mu.Lock()
	fs.redirectTo = ""
	fs.mu.Unlock()

	// Hostile DeviceLabel with control chars and bidi override is sanitized.
	s1, err := OpenOrCreate(ctx, Options{
		BaseURL: fs.url(), Token: testToken, Passphrase: testPass,
		Iterations: testIter, SaveDelay: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s1.Close()

	fs.mu.Lock()
	fs.leaseLabel = "\x1b[31mEvil\u202eDevice\n\x00" + strings.Repeat("A", 200)
	fs.mu.Unlock()

	_, err = Open(ctx, Options{BaseURL: fs.url(), Token: testToken, Passphrase: testPass})
	var lhe *LeaseHeldError
	if !errors.As(err, &lhe) {
		t.Fatalf("Open = %v, want *LeaseHeldError", err)
	}
	if strings.ContainsAny(lhe.DeviceLabel, "\x1b\n\x00\u202e") || len([]rune(lhe.DeviceLabel)) > MaxDeviceLabelRunes {
		t.Fatalf("unsanitized DeviceLabel: %q", lhe.DeviceLabel)
	}
}

func TestOrphanGCOnOpen(t *testing.T) {
	fs := newFakeServer(t, 4<<20, 60*time.Second)
	ctx := context.Background()

	s, err := OpenOrCreate(ctx, Options{
		BaseURL: fs.url(), Token: testToken, Passphrase: testPass,
		Iterations: testIter, SaveDelay: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Put("prefs.json", []byte(`{"theme":"dark"}`))
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()

	// Inject an unreferenced orphan blob (e.g. from a crashed large upload).
	orphanID, _ := randomHexID()
	fs.mu.Lock()
	fs.blobs[orphanID] = bytes.Repeat([]byte("z"), 4096)
	beforeCount := len(fs.blobs)
	fs.mu.Unlock()
	if beforeCount != 2 {
		t.Fatalf("beforeCount = %d, want 2", beforeCount)
	}

	s2, err := Open(ctx, Options{BaseURL: fs.url(), Token: testToken, Passphrase: testPass})
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()

	fs.mu.Lock()
	_, stillThere := fs.blobs[orphanID]
	afterCount := len(fs.blobs)
	fs.mu.Unlock()
	if stillThere || afterCount != 1 {
		t.Fatalf("orphan not reclaimed: stillThere=%v afterCount=%d", stillThere, afterCount)
	}
}

func TestLeaseConflictExpiryAndTakeover(t *testing.T) {
	fs := newFakeServer(t, 4<<20, 60*time.Second)
	ctx := context.Background()

	s1, err := OpenOrCreate(ctx, Options{
		BaseURL: fs.url(), Token: testToken, Passphrase: testPass,
		DeviceLabel: "iPad Safari", Iterations: testIter, SaveDelay: time.Hour,
	})
	if err != nil {
		t.Fatalf("s1 OpenOrCreate: %v", err)
	}
	defer s1.Close()

	_, err = Open(ctx, Options{
		BaseURL: fs.url(), Token: testToken, Passphrase: testPass,
		DeviceLabel: "iPhone Safari",
	})
	var lhe *LeaseHeldError
	if !errors.As(err, &lhe) || !errors.Is(err, ErrLeaseHeld) {
		t.Fatalf("s2 Open = %v, want *LeaseHeldError", err)
	}
	if lhe.DeviceLabel != "iPad Safari" {
		t.Errorf("LeaseHeldError.DeviceLabel = %q, want iPad Safari", lhe.DeviceLabel)
	}

	s2, err := Open(ctx, Options{
		BaseURL: fs.url(), Token: testToken, Passphrase: testPass,
		DeviceLabel: "iPhone Safari", ForceTakeover: true, SaveDelay: time.Hour,
	})
	if err != nil {
		t.Fatalf("s2 ForceTakeover: %v", err)
	}

	_ = s1.Put("prefs.json", []byte("stale-write"))
	if err := s1.Flush(); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("s1 Flush after eviction = %v, want ErrLeaseLost", err)
	}
	if st := s1.Status(); st.State != StateLeaseLost {
		t.Fatalf("s1 state = %v, want StateLeaseLost", st.State)
	}

	fs.advance(61 * time.Second)
	s3, err := Open(ctx, Options{
		BaseURL: fs.url(), Token: testToken, Passphrase: testPass,
		DeviceLabel: "Mac Safari", SaveDelay: time.Hour,
	})
	if err != nil {
		t.Fatalf("s3 Open after expiry: %v", err)
	}
	_ = s3.Close()
	_ = s2.Close()
}

func TestQuotaEnforcement(t *testing.T) {
	// 8 KiB quota: initial 4 KiB padded manifest fits, a 5 KiB padded blob (8 KiB bucket) exceeds quota.
	fs := newFakeServer(t, 8<<10, 60*time.Second)
	ctx := context.Background()

	s, err := OpenOrCreate(ctx, Options{
		BaseURL: fs.url(), Token: testToken, Passphrase: testPass,
		Iterations: testIter, SaveDelay: time.Hour,
	})
	if err != nil {
		t.Fatalf("OpenOrCreate: %v", err)
	}
	defer s.Close()

	_ = s.Put("prefs.json", bytes.Repeat([]byte("a"), 5000))
	if err := s.Flush(); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("Flush over quota = %v, want ErrQuotaExceeded", err)
	}
	if st := s.Status(); st.State != StateQuotaExceeded {
		t.Fatalf("state = %v, want StateQuotaExceeded", st.State)
	}
	if s.Seq() != 1 {
		t.Fatalf("Seq advanced to %d despite quota failure", s.Seq())
	}
}

func TestServerUnreachableOfflineRetryAndRecovery(t *testing.T) {
	fs := newFakeServer(t, 4<<20, 60*time.Second)
	ctx := context.Background()

	syncedCh := make(chan struct{}, 8)
	s, err := OpenOrCreate(ctx, Options{
		BaseURL: fs.url(), Token: testToken, Passphrase: testPass,
		Iterations: testIter, SaveDelay: time.Hour,
		RetryBase: 30 * time.Millisecond, RetryMax: 60 * time.Millisecond,
		OnStatus: func(st Status) {
			if st.State == StateSynced && st.Seq >= 2 {
				select {
				case syncedCh <- struct{}{}:
				default:
				}
			}
		},
	})
	if err != nil {
		t.Fatalf("OpenOrCreate: %v", err)
	}

	fs.offline.Store(true)
	if err := s.Put("prefs.json", []byte(`{"theme":"dark"}`)); err != nil {
		t.Fatalf("Put while offline must succeed in memory: %v", err)
	}
	if got, err := s.Get("prefs.json"); err != nil || string(got) != `{"theme":"dark"}` {
		t.Fatalf("Get while offline = %q, %v", got, err)
	}
	if err := s.Flush(); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("Flush while offline = %v, want ErrUnreachable", err)
	}
	if s.Status().State != StateOffline {
		t.Fatalf("state = %v, want StateOffline", s.Status().State)
	}

	fs.offline.Store(false)
	select {
	case <-syncedCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for offline recovery; status=%+v", s.Status())
	}
	_ = s.Close()

	s2, err := Open(ctx, Options{BaseURL: fs.url(), Token: testToken, Passphrase: testPass})
	if err != nil {
		t.Fatalf("reopen after recovery: %v", err)
	}
	defer s2.Close()
	if got, err := s2.Get("prefs.json"); err != nil || string(got) != `{"theme":"dark"}` {
		t.Fatalf("reopened prefs = %q, %v", got, err)
	}
}

func TestOfflineConflictDoesNotOverwrite(t *testing.T) {
	fs := newFakeServer(t, 4<<20, 60*time.Second)
	ctx := context.Background()

	s1, err := OpenOrCreate(ctx, Options{
		BaseURL: fs.url(), Token: testToken, Passphrase: testPass,
		Iterations: testIter, SaveDelay: time.Hour, RetryBase: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s1.Close()

	fs.offline.Store(true)
	_ = s1.Put("prefs.json", []byte("s1-offline"))
	_ = s1.Flush()
	if s1.Status().State != StateOffline {
		t.Fatalf("s1 state = %v, want StateOffline", s1.Status().State)
	}

	fs.offline.Store(false)
	fs.advance(61 * time.Second)
	s2, err := Open(ctx, Options{BaseURL: fs.url(), Token: testToken, Passphrase: testPass, SaveDelay: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	_ = s2.Put("prefs.json", []byte("s2-newer"))
	if err := s2.Flush(); err != nil {
		t.Fatal(err)
	}
	_ = s2.Close()

	if err := s1.Flush(); !errors.Is(err, ErrConflict) {
		t.Fatalf("s1 Flush = %v, want ErrConflict", err)
	}
	if s1.Status().State != StateConflict {
		t.Fatalf("s1 state = %v, want StateConflict", s1.Status().State)
	}

	s3, err := Open(ctx, Options{BaseURL: fs.url(), Token: testToken, Passphrase: testPass})
	if err != nil {
		t.Fatal(err)
	}
	defer s3.Close()
	if got, err := s3.Get("prefs.json"); err != nil || string(got) != "s2-newer" {
		t.Fatalf("server prefs = %q, %v; want s2-newer", got, err)
	}
}

func TestLargeBlobSeparateUpload(t *testing.T) {
	fs := newFakeServer(t, 4<<20, 60*time.Second)
	ctx := context.Background()

	s, err := OpenOrCreate(ctx, Options{
		BaseURL: fs.url(), Token: testToken, Passphrase: testPass,
		Iterations: testIter, SaveDelay: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	large := bytes.Repeat([]byte("0123456789abcdef"), (InlineBlobLimit/16)+100)
	if err := s.Put("large.bin", large); err != nil {
		t.Fatal(err)
	}
	if err := s.Flush(); err != nil {
		t.Fatalf("Flush large: %v", err)
	}
	_ = s.Close()

	s2, err := Open(ctx, Options{BaseURL: fs.url(), Token: testToken, Passphrase: testPass})
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	got, err := s2.Get("large.bin")
	if err != nil || !bytes.Equal(got, large) {
		t.Fatalf("Get large: len=%d err=%v, want len=%d", len(got), err, len(large))
	}
}

func FuzzDecryptBlob(f *testing.F) {
	pid := "0123456789abcdef0123456789abcdef"
	bid := "fedcba9876543210fedcba9876543210"
	keys := &Keys{
		manifestKey: bytes.Repeat([]byte{0x11}, 32),
		objectKey:   bytes.Repeat([]byte{0x22}, 32),
		vaultKey:    bytes.Repeat([]byte{0x33}, 32),
	}
	valid, _ := EncryptBlob(keys, pid, bid, "prefs.json", 1, []byte(`{"ok":true}`))
	f.Add(valid)
	f.Add([]byte("OMWPBLOB"))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = DecryptBlob(keys, pid, bid, "prefs.json", 1, data)
	})
}

func FuzzDecryptManifest(f *testing.F) {
	meta := Meta{
		Version:   FormatVersion,
		ProfileID: "0123456789abcdef0123456789abcdef",
		KDFAlg:    KDFPBKDF2SHA256,
		KDFIter:   MinIterations,
		Salt:      bytes.Repeat([]byte{0x44}, SaltBytes),
		Seq:       1,
	}
	keys := &Keys{
		manifestKey: bytes.Repeat([]byte{0x11}, 32),
		objectKey:   bytes.Repeat([]byte{0x22}, 32),
		vaultKey:    bytes.Repeat([]byte{0x33}, 32),
	}
	valid, _ := EncryptManifest(keys, meta, &Manifest{
		Version: FormatVersion, ProfileID: meta.ProfileID, Seq: 1, Entries: map[string]Entry{},
	})
	f.Add(valid)
	f.Add([]byte("OMWPMAN1"))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = DecryptManifest(keys, meta, data)
	})
}

func TestVaultProtectorRoundTripAndTamper(t *testing.T) {
	fs := newFakeServer(t, 4<<20, 60*time.Second)
	ctx := context.Background()

	s, err := OpenOrCreate(ctx, Options{
		BaseURL: fs.url(), Token: testToken, Passphrase: testPass,
		Iterations: testIter, SaveDelay: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	if s.Name() != "webprofile" {
		t.Fatalf("Name() = %q, want webprofile", s.Name())
	}

	dek := bytes.Repeat([]byte{0x5a}, 32)
	wrapped, err := s.Protect("vault-id-1234", dek)
	if err != nil {
		t.Fatalf("Protect: %v", err)
	}
	if bytes.Contains(wrapped, dek) {
		t.Fatal("wrapped blob contains plaintext DEK")
	}
	got, err := s.Unprotect("vault-id-1234", wrapped)
	if err != nil || !bytes.Equal(got, dek) {
		t.Fatalf("Unprotect = %x, %v; want %x", got, err, dek)
	}

	// Wrong vault ID (AAD mismatch) must fail.
	if _, err := s.Unprotect("vault-id-other", wrapped); !errors.Is(err, ErrTampered) {
		t.Fatalf("Unprotect wrong ID = %v, want ErrTampered", err)
	}
	// Bit-flipped blob must fail.
	bad := bytes.Clone(wrapped)
	bad[len(bad)-1] ^= 0x01
	if _, err := s.Unprotect("vault-id-1234", bad); !errors.Is(err, ErrTampered) {
		t.Fatalf("Unprotect tampered = %v, want ErrTampered", err)
	}
	// Truncated blob must fail.
	if _, err := s.Unprotect("vault-id-1234", wrapped[:10]); !errors.Is(err, ErrTampered) {
		t.Fatalf("Unprotect short = %v, want ErrTampered", err)
	}

	// After Close(), Protect and Unprotect must fail with ErrClosed.
	_ = s.Close()
	if _, err := s.Protect("vault-id-1234", dek); !errors.Is(err, ErrClosed) {
		t.Fatalf("Protect after Close = %v, want ErrClosed", err)
	}
	if _, err := s.Unprotect("vault-id-1234", wrapped); !errors.Is(err, ErrClosed) {
		t.Fatalf("Unprotect after Close = %v, want ErrClosed", err)
	}
}

func TestWebProfileBatchLimit(t *testing.T) {
	f := newFakeServer(t, 32<<20, time.Minute)
	s, err := OpenOrCreate(context.Background(), Options{BaseURL: f.url(), Token: testToken, Passphrase: testPass, SaveDelay: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// The next bucket (256 KiB) already exceeds InlineBlobLimit with its header.
	for i := range 80 {
		if err := s.Put(fmt.Sprintf("area/%d", i), make([]byte, 128<<10-4)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.blobs) != 80 {
		t.Fatalf("saved %d objects", len(f.blobs))
	}
}

func TestWebProfileOrphanRetry(t *testing.T) {
	f := newFakeServer(t, 800<<10, time.Minute)
	s, err := OpenOrCreate(context.Background(), Options{BaseURL: f.url(), Token: testToken, Passphrase: testPass, SaveDelay: time.Hour, RetryBase: time.Hour, RetryMax: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Put("large", make([]byte, 300<<10)); err != nil {
		t.Fatal(err)
	}
	f.rejectCommit.Store(true)
	for range 2 {
		if err := s.Flush(); !errors.Is(err, ErrUnreachable) {
			t.Fatalf("retry: %v", err)
		}
	}
	f.rejectCommit.Store(false)
	f.dropCommitReply.Store(true)
	if err := s.Flush(); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("lost response: %v", err)
	}
	if err := s.GC(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.blobs) != 1 || f.blobs[s.manifest.Entries["large"].BlobID] == nil {
		t.Fatal("expected only the committed object")
	}
}

func TestWebProfilePaddingLength(t *testing.T) {
	if _, err := unpadPlaintext([]byte{0x80, 0, 0, 0}, MaxPlainBytes); !errors.Is(err, ErrTampered) {
		t.Fatalf("length overflow: %v", err)
	}
}

func TestCacheBudget(t *testing.T) {
	s := &Store{cache: map[string][]byte{"dirty": {1}, "clean": {2}}, dirty: map[string]bool{"dirty": true}, cacheBytes: maxCacheBytes}
	if !s.cacheLocked("new", []byte{3}) || s.cache["clean"] != nil {
		t.Fatal("did not evict clean entry")
	}
	s.dirty["new"] = true
	if s.cacheLocked("dirty", []byte{4, 5}) || s.cache["dirty"][0] != 1 {
		t.Fatal("lost dirty data")
	}
}

func TestWebProfilePartialUploadQuota(t *testing.T) {
	f := newFakeServer(t, 800<<10, time.Minute)
	s, err := Create(context.Background(), Options{BaseURL: f.url(), Token: testToken, Passphrase: testPass, SaveDelay: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, key := range []string{"a", "b"} {
		if err := s.Put(key, make([]byte, 300<<10)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Flush(); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("partial upload: %v", err)
	}
	if err := s.Delete("b"); err != nil {
		t.Fatal(err)
	}
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	if s.Status().State != StateSynced {
		t.Fatal("did not recover from quota")
	}
}

func TestWebProfileForgetPassphrase(t *testing.T) {
	s := newStore(nil, Options{Passphrase: testPass}, Meta{}, nil, "", &leaseResp{}, &Manifest{})
	if s.opts.Passphrase != "" {
		t.Fatal("retained passphrase after derivation")
	}
}

func TestWebProfileUploadBurst(t *testing.T) {
	f := newFakeServer(t, 2<<20, time.Minute)
	var limited atomic.Bool
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && !limited.Swap(true) {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		f.serveHTTP(w, r)
	}))
	defer ts.Close()
	s, err := Create(context.Background(), Options{BaseURL: ts.URL + "/profile/v1", Token: testToken, Passphrase: testPass, SaveDelay: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Put("large", make([]byte, 300<<10)); err != nil {
		t.Fatal(err)
	}
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
}
