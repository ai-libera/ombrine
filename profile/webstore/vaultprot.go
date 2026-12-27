package webstore

import (
	"crypto/aes"
	"crypto/cipher"
	"errors"
)

const vaultWrapAADPrefix = "ombrine-webprofile-vaultwrap-v1\x00"

// Name implements profile/vault.Protector so passwords.vault can wrap
// its data key under the profile's HKDF-derived vault subkey without an
// OS keyring on GOOS=js.
func (s *Store) Name() string { return "webprofile" }

// Protect implements profile/vault.Protector, wrapping key with
// AES-256-GCM under the profile's vault subkey and binding vault id in
// AAD.
func (s *Store) Protect(id string, key []byte) ([]byte, error) {
	if id == "" || len(key) == 0 || len(key) > 1024 {
		return nil, errors.New("webstore: invalid vault protect arguments")
	}
	vk := s.VaultKey()
	if len(vk) != 32 {
		return nil, ErrClosed
	}
	defer clear(vk)

	blk, err := aes.NewCipher(vk)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, err
	}
	nonce, err := randomBytes(gcm.NonceSize())
	if err != nil {
		return nil, err
	}
	aad := []byte(vaultWrapAADPrefix + id)
	out := make([]byte, len(nonce), len(nonce)+len(key)+gcm.Overhead())
	copy(out, nonce)
	return gcm.Seal(out, nonce, key, aad), nil
}

// Unprotect implements profile/vault.Protector, unwrapping a data key
// previously wrapped by Protect for the same vault id.
func (s *Store) Unprotect(id string, blob []byte) ([]byte, error) {
	if id == "" || len(blob) < NonceBytes+gcmTagSize+1 || len(blob) > 4096 {
		return nil, ErrTampered
	}
	vk := s.VaultKey()
	if len(vk) != 32 {
		return nil, ErrClosed
	}
	defer clear(vk)

	blk, err := aes.NewCipher(vk)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, err
	}
	aad := []byte(vaultWrapAADPrefix + id)
	key, err := gcm.Open(nil, blob[:gcm.NonceSize()], blob[gcm.NonceSize():], aad)
	if err != nil {
		return nil, ErrTampered
	}
	return key, nil
}
