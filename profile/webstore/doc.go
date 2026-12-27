// Package webstore implements an end-to-end encrypted, remote-backed
// profile.BlobStore for the WebAssembly build of Ombrine.
//
// All encryption, key derivation, padding and manifest authentication
// happen inside the client before any bytes leave the browser tab. The
// server (cmd/wasmdemo) stores only opaque 32-hex blob identifiers,
// bucket-padded ciphertext envelopes, a monotonic manifest sequence
// counter, a lease record, and public KDF parameters (salt, algorithm,
// iteration count). The server never learns logical profile file names
// ("prefs.json", "cookies.json", "bookmarks.json", ...), exact file
// sizes or plaintext contents.
//
// # Cryptography
//
//   - Passphrase normalization: Unicode NFC (golang.org/x/text/unicode/norm),
//     minimum 12 runes (trimmed) on profile creation.
//   - KDF: PBKDF2-HMAC-SHA256 (crypto/pbkdf2) with a 32-byte random salt
//     and 600,000 default iterations (enforced bounds 600,000..2,000,000:
//     meets OWASP 2023 while preventing hostile-server Wasm DoS).
//     Argon2id/scrypt are not in the Go standard library and browser
//     WebCrypto (crypto.subtle) is unavailable on plain HTTP LAN origins.
//   - Key hierarchy: HKDF-SHA256 (crypto/hkdf) splits the master key into
//     independent manifest, object and vault subkeys bound to profileID.
//     Every encrypted blob derives a unique per-blob AES-256-GCM key
//     from the object subkey and the blob's random 16-byte ID, and every
//     encrypted manifest derives a unique per-commit AES-256-GCM key
//     from the manifest subkey and a fresh 16-byte commitSalt, eliminating
//     GCM multi-message nonce birthday bounds and retry nonce reuse.
//   - Padding: blob plaintexts are length-prefixed and zero-padded to
//     power-of-two buckets (>= 1 KiB); manifest plaintexts are padded to
//     4 KiB multiples, hiding exact object sizes and entry counts.
//   - Anti-tamper, anti-swap and anti-rollback: every blob's GCM AAD
//     binds (profileID, blobID, logicalName, objVersion, formatVersion);
//     every manifest entry records (blobID, objVersion, size, sha256)
//     with unique blobIDs; the manifest's GCM AAD binds (profileID,
//     formatVersion, seq, commitSalt, salt, kdfIter, kdfAlg). Unlock
//     verifies the passphrase against the manifest before acquiring or
//     taking over any server lease, and rejects any seq mismatch or
//     regression below lastSeenSeq / MinSeq.
//
// # Concurrency & Offline Resilience
//
// A server-side lease with TTL keeps two tabs or devices from
// overwriting each other; a second device receives *LeaseHeldError with
// the holder's public label and expiry. Writes through Put/Delete update an in-memory cache
// immediately and are debounced into atomic manifest commits. When the
// server is unreachable, the browser keeps working in memory, reports
// StateOffline via OnStatus, and retries with exponential backoff; if
// an earlier commit landed before a network drop, recovery verifies the
// server's manifest digest and resumes cleanly.
package webstore
