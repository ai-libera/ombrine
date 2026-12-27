package webstore

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Format and security bounds.
const (
	FormatVersion = 1

	KDFPBKDF2SHA256 = 1

	// DefaultIterations matches OWASP's PBKDF2-HMAC-SHA256 guidance and
	// profile/vault.DefaultIter while staying responsive (~0.3-1.2 s) in
	// single-threaded WebAssembly on mobile devices. MinIterations
	// prevents KDF downgrade; MaxIterations prevents hostile-server tab
	// freeze DoS in WebAssembly.
	DefaultIterations = 600000
	MinIterations     = 600000
	MaxIterations     = 2000000

	MinPassphraseLen   = 12
	MaxPassphraseBytes = 1024

	SaltBytes       = 32
	CommitSaltBytes = 16
	NonceBytes      = 12
	IDBytes         = 16 // 32 lowercase hex chars

	// Padding buckets (hidden inside AES-256-GCM ciphertext).
	BlobPadMin     = 1 << 10 // 1 KiB minimum padded blob payload
	ManifestPadMod = 4 << 10 // 4 KiB manifest padding quantum

	// Object and manifest size caps (matching cmd/wasmdemo limits).
	// Padded blob payloads are capped at MaxObjectBytes so envelope
	// size never exceeds MaxObjectBytes + blobHeaderSize + gcmTagSize.
	MaxObjectBytes   = 16 << 20 // 16 MiB cap per blob (including 4B length prefix + padding)
	MaxPlainBytes    = MaxObjectBytes - 4
	MaxManifestBytes = 4 << 20 // 4 MiB padded manifest cap
	MaxObjects       = 4096
	MaxLogicalName   = 512
	InlineBlobLimit  = 256 << 10 // small blobs go inline in POST /commit

	MaxDeviceLabelRunes = 64

	DefaultSaveDelay   = time.Second
	DefaultLeaseTTL    = 60 * time.Second
	MinRenewInterval   = 2 * time.Second
	MaxRenewInterval   = 2 * time.Minute
	DefaultRetryBase   = 2 * time.Second
	DefaultRetryMax    = 30 * time.Second
	DefaultHTTPTimeout = 15 * time.Second
)

// Errors returned by webstore operations.
var (
	ErrWeakPassphrase     = errors.New("webstore: passphrase must be at least 12 characters")
	ErrWrongPassphrase    = errors.New("webstore: wrong passphrase or damaged manifest")
	ErrTampered           = errors.New("webstore: authentication failed (corrupt, swapped or modified object)")
	ErrRollback           = errors.New("webstore: server manifest sequence rolled back or mismatched")
	ErrLeaseHeld          = errors.New("webstore: profile is currently in use on another device")
	ErrLeaseLost          = errors.New("webstore: profile lease was lost or taken over by another device")
	ErrQuotaExceeded      = errors.New("webstore: profile storage quota exceeded on server")
	ErrConflict           = errors.New("webstore: profile changed on server while offline")
	ErrUnreachable        = errors.New("webstore: profile server unreachable")
	ErrTooLarge           = errors.New("webstore: object exceeds maximum allowed size")
	ErrNotInitialized     = errors.New("webstore: profile has not been initialized on server")
	ErrAlreadyInitialized = errors.New("webstore: profile is already initialized on server")
	ErrUnauthorized       = errors.New("webstore: profile server rejected token or origin")
	ErrRateLimited        = errors.New("webstore: profile server rate limit exceeded")
	ErrClosed             = errors.New("webstore: store is closed")
	ErrInvalidKey         = errors.New("webstore: invalid logical key")
)

// LeaseHeldError wraps ErrLeaseHeld with details for the UI so the user
// knows which device holds the profile and when the lease expires.
type LeaseHeldError struct {
	DeviceLabel string
	ExpiresAt   time.Time
}

func (e *LeaseHeldError) Error() string {
	if e.DeviceLabel != "" {
		return fmt.Sprintf("webstore: profile is in use by %q until %s", e.DeviceLabel, e.ExpiresAt.UTC().Format(time.RFC3339))
	}
	return fmt.Sprintf("webstore: profile is in use on another device until %s", e.ExpiresAt.UTC().Format(time.RFC3339))
}

func (e *LeaseHeldError) Unwrap() error { return ErrLeaseHeld }

// Meta is the public, non-secret profile header stored server-side in
// meta.json and authenticated inside every manifest's GCM AAD.
type Meta struct {
	Version   int       `json:"version"`
	ProfileID string    `json:"profileId"` // 32 lowercase hex chars
	KDFAlg    int       `json:"kdfAlg"`    // KDFPBKDF2SHA256
	KDFIter   int       `json:"kdfIter"`   // MinIterations..MaxIterations
	Salt      []byte    `json:"salt"`      // 32 random bytes (base64 in JSON)
	Seq       uint64    `json:"seq"`       // latest committed manifest sequence
	CreatedAt time.Time `json:"createdAt"`
}

// Validate checks that m's fields are well-formed and within bounds.
func (m Meta) Validate() error {
	if m.Version != FormatVersion {
		return fmt.Errorf("webstore: unsupported meta version %d", m.Version)
	}
	if !ValidHexID(m.ProfileID) {
		return errors.New("webstore: invalid profileId")
	}
	if m.KDFAlg != KDFPBKDF2SHA256 {
		return fmt.Errorf("webstore: unsupported KDF algorithm %d", m.KDFAlg)
	}
	if m.KDFIter < MinIterations || m.KDFIter > MaxIterations {
		return fmt.Errorf("webstore: KDF iterations %d out of bounds [%d, %d]", m.KDFIter, MinIterations, MaxIterations)
	}
	if len(m.Salt) != SaltBytes {
		return fmt.Errorf("webstore: invalid salt length %d", len(m.Salt))
	}
	return nil
}

// Manifest is the encrypted directory of all live logical objects in
// the profile. The server never sees its plaintext.
type Manifest struct {
	Version   int              `json:"v"`
	ProfileID string           `json:"profileId"`
	Seq       uint64           `json:"seq"`
	UpdatedAt int64            `json:"updatedAt"` // Unix seconds UTC
	Entries   map[string]Entry `json:"entries"`
}

// Entry describes one logical file stored as an opaque encrypted blob.
type Entry struct {
	BlobID  string `json:"blobId"`  // 32 lowercase hex chars
	Version uint64 `json:"version"` // monotonic per-object counter (>= 1)
	Size    int    `json:"size"`    // unpadded plaintext byte length
	SHA256  string `json:"sha256"`  // 64 lowercase hex chars of ciphertext envelope
}

// State describes the store's sync health for non-blocking UI notices.
type State int

const (
	StateSynced State = iota
	StatePending
	StateOffline
	StateLeaseLost
	StateConflict
	StateQuotaExceeded
	StateClosed
)

func (s State) String() string {
	switch s {
	case StateSynced:
		return "synced"
	case StatePending:
		return "pending"
	case StateOffline:
		return "offline"
	case StateLeaseLost:
		return "lease-lost"
	case StateConflict:
		return "conflict"
	case StateQuotaExceeded:
		return "quota-exceeded"
	case StateClosed:
		return "closed"
	default:
		return "unknown"
	}
}

// Status is delivered to Options.OnStatus whenever sync health changes.
type Status struct {
	State      State
	Seq        uint64
	UpdatedAt  time.Time
	Pending    int
	UsedBytes  int64
	QuotaBytes int64
	Err        error
}

// ServerStatus is the unauthenticated-by-passphrase summary returned by
// Inspect so the unlock UI knows whether to show setup, unlock, or a
// lease warning.
type ServerStatus struct {
	Initialized bool
	Seq         uint64
	LeaseHeld   bool
	DeviceLabel string
	ExpiresAt   time.Time
	UsedBytes   int64
	QuotaBytes  int64
}

// ValidHexID reports whether s is a 32-character lowercase hex ID.
func ValidHexID(s string) bool {
	if len(s) != IDBytes*2 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// validSHA256Hex reports whether s is a 64-character lowercase hex hash.
func validSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// ValidLogicalKey validates a slash-separated relative profile key
// (e.g. "prefs.json", "localstorage/abcd.json").
func ValidLogicalKey(key string) bool {
	if key == "" || len(key) > MaxLogicalName {
		return false
	}
	if strings.HasPrefix(key, "/") || strings.HasSuffix(key, "/") || strings.Contains(key, "\\") {
		return false
	}
	for i := 0; i < len(key); i++ {
		if key[i] == 0 || key[i] < 0x20 || key[i] == 0x7f {
			return false
		}
	}
	for _, seg := range strings.Split(key, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// SanitizeDeviceLabel strips control characters, Unicode bidi overrides,
// and bounds a server- or user-supplied device label for safe display.
func SanitizeDeviceLabel(s string) string {
	s = strings.TrimSpace(s)
	var b strings.Builder
	n := 0
	for _, r := range s {
		if n >= MaxDeviceLabelRunes {
			break
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || isBidiControl(r) || r == utf8.RuneError {
			continue
		}
		b.WriteRune(r)
		n++
	}
	return strings.TrimSpace(b.String())
}

func isBidiControl(r rune) bool {
	return (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) || r == 0x200e || r == 0x200f || r == 0x061c
}
