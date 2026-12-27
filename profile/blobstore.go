package profile

import (
	"errors"
	"time"

	"browser/netload"
)

// BlobStore is a logical-path key-value store for profiles that do not
// live on a local filesystem (such as the WebAssembly build's
// end-to-end encrypted remote profile). Logical keys are slash-separated
// relative paths like "prefs.json", "cookies.json", "hsts.json",
// "bookmarks.json", "history.jsonl", "session.json", "favicons.json" or
// "localstorage/<hash>.json". Desktop profiles leave Profile.store nil
// and use the local filesystem directly with zero overhead.
type BlobStore interface {
	// Get returns the plaintext bytes stored under key, or (nil, nil)
	// when key does not exist.
	Get(key string) ([]byte, error)
	// Put stores data under key. Implementations may buffer writes in
	// memory and flush them in debounced batches.
	Put(key string, data []byte) error
	// Delete removes key. Deleting an absent key is not an error.
	Delete(key string) error
	// List returns logical keys starting with prefix ("" for all keys).
	List(prefix string) ([]string, error)
	// Flush persists any buffered changes immediately.
	Flush() error
	// Close flushes pending changes and releases remote resources/leases.
	Close() error
}

// OpenStore opens a profile backed by store instead of a local
// directory. Preferences (including site settings and permissions),
// persistent cookies, HSTS, bookmarks, browsing history, session state,
// favicons and localStorage are loaded from and saved to store. The
// profile keeps Dir() == "" so local-filesystem callers never attempt
// OS file I/O against it.
func OpenStore(store BlobStore, saveDelay time.Duration) (*Profile, error) {
	if store == nil {
		return nil, errors.New("profile: nil BlobStore")
	}
	if saveDelay <= 0 {
		saveDelay = DefaultSaveDelay
	}
	// Fail unlock before installing any savers. An unreadable object is
	// different from an authenticated file with an unknown document format.
	core := map[string][]byte{}
	for _, name := range []string{"cookies.json", "hsts.json", "history.jsonl", "bookmarks.json", prefsFileName} {
		data, err := store.Get(name)
		if err != nil {
			return nil, err
		}
		core[name] = data
	}
	p := &Profile{
		store:     store,
		jar:       netload.NewCookieJar(),
		hsts:      netload.NewHSTS(),
		cache:     netload.NewCache(0),
		net:       netload.NewNetworkState(true),
		ns:        newNamespace("remote:"),
		saveDelay: saveDelay,
	}
	p.cookieSaver = saverIf(p.decodeCookies(core["cookies.json"]), saveDelay, p.saveCookies)
	p.jar.OnChange = p.cookieSaver.mark

	p.hstsSaver = saverIf(p.decodeHSTS(core["hsts.json"]), saveDelay, p.saveHSTS)
	p.hsts.OnChange = p.hstsSaver.mark

	p.storage = newStorageSetStore(store, saveDelay)
	p.sm = newStorageManager(p, "", 0)
	p.history = openHistoryStore(store, saveDelay, core["history.jsonl"])
	p.bookmarks = openBookmarksStore(store, core["bookmarks.json"])
	p.prefs = openPrefsStore(store, core[prefsFileName])
	p.clearOnExit()
	return p, nil
}

// Remote reports whether p is backed by a BlobStore rather than local
// disk or pure memory.
func (p *Profile) Remote() bool { return p != nil && p.store != nil }

// Store returns p's remote BlobStore, or nil for local-disk and
// in-memory profiles.
func (p *Profile) Store() BlobStore {
	if p == nil {
		return nil
	}
	return p.store
}

// Persistent reports whether p saves state either to local disk or to a
// remote BlobStore. Callers that need a local filesystem path must still
// check Dir() != "" (or !InMemory()).
func (p *Profile) Persistent() bool { return p != nil && (p.dir != "" || p.store != nil) }
