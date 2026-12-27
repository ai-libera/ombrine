package webstore

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

var (
	blobMagic     = []byte("OMWPBLOB")
	manifestMagic = []byte("OMWPMAN1")
)

const (
	blobHeaderSize     = 8 + 2 + NonceBytes                       // magic + version + nonce
	manifestHeaderSize = 8 + 2 + 8 + CommitSaltBytes + NonceBytes // magic + version + seq + commitSalt + nonce
	gcmTagSize         = 16
	padLenPrefix       = 4
)

// Keys holds the derived AES-256 subkeys for an unlocked profile.
// All methods are goroutine-safe; call Zero when closing or locking.
type Keys struct {
	mu          sync.RWMutex
	manifestKey []byte
	objectKey   []byte
	vaultKey    []byte
}

// Zero overwrites all derived key material in memory.
func (k *Keys) Zero() {
	if k == nil {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	clear(k.manifestKey)
	clear(k.objectKey)
	clear(k.vaultKey)
	k.manifestKey = nil
	k.objectKey = nil
	k.vaultKey = nil
}

// VaultKey returns a copy of the vault-wrapping subkey (caller must
// clear it after use). Returns nil if zeroed.
func (k *Keys) VaultKey() []byte {
	if k == nil {
		return nil
	}
	k.mu.RLock()
	defer k.mu.RUnlock()
	if len(k.vaultKey) == 0 {
		return nil
	}
	return bytes.Clone(k.vaultKey)
}

func (k *Keys) cloneManifestKey() ([]byte, error) {
	if k == nil {
		return nil, ErrClosed
	}
	k.mu.RLock()
	defer k.mu.RUnlock()
	if len(k.manifestKey) != 32 {
		return nil, ErrClosed
	}
	return bytes.Clone(k.manifestKey), nil
}

func (k *Keys) cloneObjectKey() ([]byte, error) {
	if k == nil {
		return nil, ErrClosed
	}
	k.mu.RLock()
	defer k.mu.RUnlock()
	if len(k.objectKey) != 32 {
		return nil, ErrClosed
	}
	return bytes.Clone(k.objectKey), nil
}

// ValidatePassphrase checks passphrase strength for creating a new
// profile (NFC-normalized, at least MinPassphraseLen runes after trim,
// bounded length, valid UTF-8).
func ValidatePassphrase(passphrase string) error {
	if len(passphrase) > MaxPassphraseBytes || !utf8.ValidString(passphrase) {
		return ErrWeakPassphrase
	}
	trimmed := strings.TrimSpace(norm.NFC.String(passphrase))
	if utf8.RuneCountInString(trimmed) < MinPassphraseLen {
		return ErrWeakPassphrase
	}
	return nil
}

// DeriveKeys derives the profile's manifest, object and vault subkeys
// from passphrase and meta using PBKDF2-HMAC-SHA256 + HKDF-SHA256.
func DeriveKeys(passphrase string, meta Meta) (*Keys, error) {
	if err := meta.Validate(); err != nil {
		return nil, err
	}
	if len(passphrase) == 0 || len(passphrase) > MaxPassphraseBytes || !utf8.ValidString(passphrase) {
		return nil, ErrWrongPassphrase
	}
	normPass := norm.NFC.String(passphrase)
	master, err := pbkdf2.Key(sha256.New, normPass, meta.Salt, meta.KDFIter, 32)
	if err != nil {
		return nil, err
	}
	defer clear(master)

	mk, err := hkdf.Key(sha256.New, master, meta.Salt, "ombrine-webprofile-v1-manifest|"+meta.ProfileID, 32)
	if err != nil {
		return nil, err
	}
	ok, err := hkdf.Key(sha256.New, master, meta.Salt, "ombrine-webprofile-v1-object|"+meta.ProfileID, 32)
	if err != nil {
		clear(mk)
		return nil, err
	}
	vk, err := hkdf.Key(sha256.New, master, meta.Salt, "ombrine-webprofile-v1-vault|"+meta.ProfileID, 32)
	if err != nil {
		clear(mk)
		clear(ok)
		return nil, err
	}
	return &Keys{manifestKey: mk, objectKey: ok, vaultKey: vk}, nil
}

func randomHexID() (string, error) {
	var b [IDBytes]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func randomBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return b, nil
}

// padBlobPlaintext wraps plain as uint32_be(len) || plain || zeros,
// padded to a power-of-two bucket >= BlobPadMin (capped at
// MaxObjectBytes) so the server never learns exact file sizes.
func padBlobPlaintext(plain []byte) ([]byte, error) {
	if len(plain) > MaxPlainBytes {
		return nil, ErrTooLarge
	}
	need := padLenPrefix + len(plain)
	bucket := BlobPadMin
	for bucket < need && bucket < MaxObjectBytes {
		bucket <<= 1
	}
	if bucket > MaxObjectBytes {
		bucket = MaxObjectBytes
	}
	out := make([]byte, bucket)
	binary.BigEndian.PutUint32(out[0:4], uint32(len(plain)))
	copy(out[4:], plain)
	return out, nil
}

// padManifestPlaintext wraps plain as uint32_be(len) || plain || zeros,
// padded up to a multiple of ManifestPadMod (capped at MaxManifestBytes)
// so the server cannot count exact manifest entries from size deltas.
func padManifestPlaintext(plain []byte) ([]byte, error) {
	if len(plain) > MaxManifestBytes-padLenPrefix {
		return nil, ErrTooLarge
	}
	need := padLenPrefix + len(plain)
	rem := need % ManifestPadMod
	total := need
	if rem != 0 {
		total += ManifestPadMod - rem
	}
	if total > MaxManifestBytes {
		total = MaxManifestBytes
	}
	out := make([]byte, total)
	binary.BigEndian.PutUint32(out[0:4], uint32(len(plain)))
	copy(out[4:], plain)
	return out, nil
}

// unpadPlaintext verifies length prefix and all-zero padding bytes.
func unpadPlaintext(padded []byte, maxPlain int) ([]byte, error) {
	if len(padded) < padLenPrefix {
		return nil, ErrTampered
	}
	n := binary.BigEndian.Uint32(padded[0:4])
	if uint64(n) > uint64(maxPlain) || padLenPrefix+uint64(n) > uint64(len(padded)) {
		return nil, ErrTampered
	}
	// Verify every padding byte is zero in constant time.
	var nz byte
	for _, b := range padded[padLenPrefix+int(n):] {
		nz |= b
	}
	if nz != 0 {
		return nil, ErrTampered
	}
	if n == 0 {
		return []byte{}, nil
	}
	out := make([]byte, n)
	copy(out, padded[padLenPrefix:padLenPrefix+int(n)])
	return out, nil
}

func blobAAD(profileID, blobID, logicalName string, objVersion uint64) []byte {
	var buf bytes.Buffer
	buf.WriteString("ombrine-webprofile-blob-v1\x00")
	buf.WriteString(profileID)
	buf.WriteByte(0)
	buf.WriteString(blobID)
	buf.WriteByte(0)
	buf.WriteString(logicalName)
	buf.WriteByte(0)
	var tail [10]byte
	binary.BigEndian.PutUint64(tail[0:8], objVersion)
	binary.BigEndian.PutUint16(tail[8:10], FormatVersion)
	buf.Write(tail[:])
	return buf.Bytes()
}

func manifestAAD(meta Meta, seq uint64, commitSalt []byte) []byte {
	var buf bytes.Buffer
	buf.WriteString("ombrine-webprofile-manifest-v1\x00")
	buf.WriteString(meta.ProfileID)
	buf.WriteByte(0)
	var hdr [10]byte
	binary.BigEndian.PutUint16(hdr[0:2], FormatVersion)
	binary.BigEndian.PutUint64(hdr[2:10], seq)
	buf.Write(hdr[:])
	buf.WriteByte(0)
	buf.Write(commitSalt)
	buf.WriteByte(0)
	buf.Write(meta.Salt)
	var kdfBuf [5]byte
	binary.BigEndian.PutUint32(kdfBuf[0:4], uint32(meta.KDFIter))
	kdfBuf[4] = byte(meta.KDFAlg)
	buf.Write(kdfBuf[:])
	return buf.Bytes()
}

func deriveBlobKey(keys *Keys, profileID, blobID string) ([]byte, error) {
	ok, err := keys.cloneObjectKey()
	if err != nil {
		return nil, err
	}
	defer clear(ok)
	idBytes, err := hex.DecodeString(blobID)
	if err != nil || len(idBytes) != IDBytes {
		return nil, errors.New("webstore: invalid blobID")
	}
	return hkdf.Key(sha256.New, ok, idBytes, "ombrine-webprofile-v1-blobkey|"+profileID, 32)
}

func deriveCommitManifestKey(keys *Keys, profileID string, commitSalt []byte) ([]byte, error) {
	if len(commitSalt) != CommitSaltBytes {
		return nil, ErrTampered
	}
	mk, err := keys.cloneManifestKey()
	if err != nil {
		return nil, err
	}
	defer clear(mk)
	return hkdf.Key(sha256.New, mk, commitSalt, "ombrine-webprofile-v1-mankey|"+profileID, 32)
}

// EncryptBlob pads and seals plaintext for logicalName at objVersion
// under a per-blob AES-256-GCM key derived from keys.objectKey and
// blobID.
func EncryptBlob(keys *Keys, profileID, blobID, logicalName string, objVersion uint64, plaintext []byte) ([]byte, error) {
	if !ValidHexID(profileID) || !ValidHexID(blobID) || !ValidLogicalKey(logicalName) || objVersion == 0 {
		return nil, ErrInvalidKey
	}
	padded, err := padBlobPlaintext(plaintext)
	if err != nil {
		return nil, err
	}
	defer clear(padded)

	bk, err := deriveBlobKey(keys, profileID, blobID)
	if err != nil {
		return nil, err
	}
	defer clear(bk)

	blk, err := aes.NewCipher(bk)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, err
	}
	nonce, err := randomBytes(NonceBytes)
	if err != nil {
		return nil, err
	}
	aad := blobAAD(profileID, blobID, logicalName, objVersion)
	out := make([]byte, blobHeaderSize, blobHeaderSize+len(padded)+gcmTagSize)
	copy(out[0:8], blobMagic)
	binary.BigEndian.PutUint16(out[8:10], FormatVersion)
	copy(out[10:22], nonce)
	out = gcm.Seal(out, nonce, padded, aad)
	return out, nil
}

// BlobEnvelopeValid reports whether envelope has a valid blob header
// and bounded size (server-side structural check without decrypting).
func BlobEnvelopeValid(envelope []byte) bool {
	if len(envelope) < blobHeaderSize+BlobPadMin+gcmTagSize || len(envelope) > MaxObjectBytes+blobHeaderSize+gcmTagSize {
		return false
	}
	return bytes.Equal(envelope[0:8], blobMagic) && binary.BigEndian.Uint16(envelope[8:10]) == FormatVersion
}

// DecryptBlob authenticates, decrypts and unpads an object envelope.
// Any bit flip, object swap, version rollback, padding corruption or
// cross-profile transplant fails with ErrTampered.
func DecryptBlob(keys *Keys, profileID, blobID, logicalName string, objVersion uint64, envelope []byte) ([]byte, error) {
	if !ValidHexID(profileID) || !ValidHexID(blobID) || !ValidLogicalKey(logicalName) || objVersion == 0 {
		return nil, ErrInvalidKey
	}
	if len(envelope) < blobHeaderSize+padLenPrefix+gcmTagSize || len(envelope) > MaxObjectBytes+blobHeaderSize+gcmTagSize {
		return nil, ErrTampered
	}
	if !bytes.Equal(envelope[0:8], blobMagic) {
		return nil, ErrTampered
	}
	if binary.BigEndian.Uint16(envelope[8:10]) != FormatVersion {
		return nil, ErrTampered
	}
	bk, err := deriveBlobKey(keys, profileID, blobID)
	if err != nil {
		return nil, err
	}
	defer clear(bk)

	blk, err := aes.NewCipher(bk)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, err
	}
	nonce := envelope[10:22]
	ct := envelope[22:]
	aad := blobAAD(profileID, blobID, logicalName, objVersion)
	padded, err := gcm.Open(nil, nonce, ct, aad)
	if err != nil {
		return nil, ErrTampered
	}
	defer clear(padded)
	return unpadPlaintext(padded, MaxPlainBytes)
}

// EncryptManifest pads and seals m into a versioned manifest envelope
// using a fresh 16-byte per-commit key derivation salt and 12-byte
// random nonce, with seq, commitSalt, profileID and KDF parameters
// bound in GCM AAD.
func EncryptManifest(keys *Keys, meta Meta, m *Manifest) ([]byte, error) {
	if err := meta.Validate(); err != nil {
		return nil, err
	}
	if m == nil || m.Version != FormatVersion || m.ProfileID != meta.ProfileID || m.Seq == 0 {
		return nil, errors.New("webstore: invalid manifest")
	}
	if len(m.Entries) > MaxObjects {
		return nil, ErrTooLarge
	}
	plain, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	padded, err := padManifestPlaintext(plain)
	if err != nil {
		return nil, err
	}
	defer clear(padded)

	commitSalt, err := randomBytes(CommitSaltBytes)
	if err != nil {
		return nil, err
	}
	ck, err := deriveCommitManifestKey(keys, meta.ProfileID, commitSalt)
	if err != nil {
		return nil, err
	}
	defer clear(ck)

	blk, err := aes.NewCipher(ck)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, err
	}
	nonce, err := randomBytes(NonceBytes)
	if err != nil {
		return nil, err
	}
	aad := manifestAAD(meta, m.Seq, commitSalt)
	out := make([]byte, manifestHeaderSize, manifestHeaderSize+len(padded)+gcmTagSize)
	copy(out[0:8], manifestMagic)
	binary.BigEndian.PutUint16(out[8:10], FormatVersion)
	binary.BigEndian.PutUint64(out[10:18], m.Seq)
	copy(out[18:34], commitSalt)
	copy(out[34:46], nonce)
	out = gcm.Seal(out, nonce, padded, aad)
	return out, nil
}

// ManifestEnvelopeSeq extracts the unauthenticated sequence counter from
// a manifest envelope header (authenticated by DecryptManifest via AAD).
func ManifestEnvelopeSeq(envelope []byte) (uint64, error) {
	if len(envelope) < manifestHeaderSize+padLenPrefix+gcmTagSize || len(envelope) > MaxManifestBytes+manifestHeaderSize+gcmTagSize {
		return 0, ErrTampered
	}
	if !bytes.Equal(envelope[0:8], manifestMagic) {
		return 0, ErrTampered
	}
	if binary.BigEndian.Uint16(envelope[8:10]) != FormatVersion {
		return 0, ErrTampered
	}
	seq := binary.BigEndian.Uint64(envelope[10:18])
	if seq == 0 {
		return 0, ErrTampered
	}
	return seq, nil
}

// DecryptManifest authenticates, unpads and validates a manifest
// envelope. On GCM failure it returns ErrWrongPassphrase (callers who
// already know the key is valid should treat it as tampering).
func DecryptManifest(keys *Keys, meta Meta, envelope []byte) (*Manifest, error) {
	if err := meta.Validate(); err != nil {
		return nil, err
	}
	headerSeq, err := ManifestEnvelopeSeq(envelope)
	if err != nil {
		return nil, err
	}
	commitSalt := envelope[18:34]
	nonce := envelope[34:46]
	ct := envelope[46:]

	ck, err := deriveCommitManifestKey(keys, meta.ProfileID, commitSalt)
	if err != nil {
		return nil, err
	}
	defer clear(ck)

	blk, err := aes.NewCipher(ck)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, err
	}
	aad := manifestAAD(meta, headerSeq, commitSalt)
	padded, err := gcm.Open(nil, nonce, ct, aad)
	if err != nil {
		return nil, ErrWrongPassphrase
	}
	defer clear(padded)

	plain, err := unpadPlaintext(padded, MaxManifestBytes-padLenPrefix)
	if err != nil {
		return nil, ErrTampered
	}
	defer clear(plain)

	var m Manifest
	dec := json.NewDecoder(bytes.NewReader(plain))
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrTampered, err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return nil, ErrTampered
	}
	if m.Version != FormatVersion || m.ProfileID != meta.ProfileID || m.Seq != headerSeq {
		return nil, ErrTampered
	}
	if len(m.Entries) > MaxObjects {
		return nil, ErrTampered
	}
	if m.Entries == nil {
		m.Entries = map[string]Entry{}
	}
	// Reject duplicate BlobIDs across logical keys (prevents cross-key
	// deletion or aliasing).
	seenBlobs := make(map[string]struct{}, len(m.Entries))
	for k, e := range m.Entries {
		if !ValidLogicalKey(k) || !ValidHexID(e.BlobID) || e.Version == 0 || e.Size < 0 || e.Size > MaxPlainBytes || !validSHA256Hex(e.SHA256) {
			return nil, ErrTampered
		}
		if _, dup := seenBlobs[e.BlobID]; dup {
			return nil, ErrTampered
		}
		seenBlobs[e.BlobID] = struct{}{}
	}
	return &m, nil
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func equalDigest(a, b string) bool {
	return len(a) == len(b) && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
