package vault_test

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"sync"
	"testing"

	"browser/profile/vault"
)

type memStore struct {
	mu    sync.Mutex
	blobs map[string][]byte
}

func newMemStore() *memStore { return &memStore{blobs: map[string][]byte{}} }

func (m *memStore) Get(key string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.blobs[key]
	if !ok {
		return nil, nil
	}
	return bytes.Clone(b), nil
}

func (m *memStore) Put(key string, data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.blobs[key] = bytes.Clone(data)
	return nil
}

func (m *memStore) Delete(key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.blobs, key)
	return nil
}

type fakeProtector struct {
	key []byte
}

func (f fakeProtector) Name() string { return "webprofile" }

func (f fakeProtector) Protect(id string, key []byte) ([]byte, error) {
	blk, err := aes.NewCipher(f.key)
	if err != nil {
		return nil, err
	}
	g, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, g.NonceSize())
	_, _ = rand.Read(nonce)
	return append(nonce, g.Seal(nil, nonce, key, []byte(id))...), nil
}

func (f fakeProtector) Unprotect(id string, blob []byte) ([]byte, error) {
	blk, err := aes.NewCipher(f.key)
	if err != nil {
		return nil, err
	}
	g, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, err
	}
	if len(blob) < g.NonceSize()+g.Overhead() {
		return nil, errors.New("short")
	}
	return g.Open(nil, blob[:g.NonceSize()], blob[g.NonceSize():], []byte(id))
}

func TestVaultOverBlobStoreRoundTripAndReset(t *testing.T) {
	st := newMemStore()
	prot := fakeProtector{key: bytes.Repeat([]byte{0x77}, 32)}

	// Open via NewPendingStore + Load (as ui/passwords.go does).
	v := vault.NewPendingStore(st)
	if state, _ := v.State(); state != vault.StateLocked {
		t.Fatalf("pending state = %v, want StateLocked", state)
	}
	v.Load(vault.Options{Protector: prot})
	if state, err := v.State(); state != vault.StateOpen {
		t.Fatalf("loaded state = %v (err=%v), want StateOpen", state, err)
	}
	if err := v.SaveLogin("https://bank.example", "alice", "s3cr3t-pw!", false); err != nil {
		t.Fatalf("SaveLogin: %v", err)
	}
	if err := v.Never("https://nosave.example"); err != nil {
		t.Fatalf("Never: %v", err)
	}
	if _, err := v.SaveAddress(vault.Address{GivenName: "Alice", FamilyName: "Example", Email: "alice@example.org"}); err != nil {
		t.Fatalf("SaveAddress: %v", err)
	}
	v.Close()

	// Stored passwords.vault blob must not contain plaintext password or username.
	raw, _ := st.Get(vault.FileName)
	if len(raw) == 0 {
		t.Fatal("passwords.vault was not written to BlobStore")
	}
	if bytes.Contains(raw, []byte("s3cr3t-pw!")) || bytes.Contains(raw, []byte("alice@example.org")) {
		t.Fatal("passwords.vault blob leaked plaintext")
	}

	// Reopen with OpenStore and verify logins, never-save list and addresses.
	v2 := vault.OpenStore(st, vault.Options{Protector: prot})
	if state, err := v2.State(); state != vault.StateOpen {
		t.Fatalf("reopened state = %v (err=%v), want StateOpen", state, err)
	}
	logins := v2.Logins()
	if len(logins) != 1 || logins[0].Username != "alice" || logins[0].Password != "s3cr3t-pw!" {
		t.Fatalf("reopened logins = %+v", logins)
	}
	if !v2.IsNever("https://nosave.example") {
		t.Fatal("reopened vault lost never-save origin")
	}
	addrs := v2.Addresses()
	if len(addrs) != 1 || addrs[0].Email != "alice@example.org" {
		t.Fatalf("reopened addresses = %+v", addrs)
	}
	v2.Close()

	// Corrupt passwords.vault: must open StateBroken, never overwrite, and Reset saves .bad copy.
	corrupt := bytes.Clone(raw)
	corrupt[len(corrupt)-1] ^= 0xff
	_ = st.Put(vault.FileName, corrupt)
	v3 := vault.OpenStore(st, vault.Options{Protector: prot})
	if state, _ := v3.State(); state != vault.StateBroken {
		t.Fatalf("corrupt state = %v, want StateBroken", state)
	}
	if err := v3.Reset(); err != nil {
		t.Fatalf("Reset: %v", err)
	}
	if state, _ := v3.State(); state != vault.StateOpen {
		t.Fatalf("state after Reset = %v, want StateOpen", state)
	}
	badCopy, _ := st.Get(vault.FileName + ".bad")
	if !bytes.Equal(badCopy, corrupt) {
		t.Fatal("Reset did not preserve corrupt blob in passwords.vault.bad")
	}
	cur, _ := st.Get(vault.FileName)
	if len(cur) != 0 {
		t.Fatalf("Reset left %d bytes in passwords.vault", len(cur))
	}
	v3.Close()
}
