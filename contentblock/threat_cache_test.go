package contentblock

import (
	"context"
	"encoding/binary"
	"hash/crc32"
	"os"
	"path/filepath"
	"testing"
)

func TestThreatCacheRoundTripAndValidation(t *testing.T) {
	b := NewThreatBuilder()
	st1 := b.AddList("phishing-filter", ThreatDeceptive, []byte("||phish.test^\n||shared.test/bad/login^\n"))
	st2 := b.AddList("urlhaus", ThreatMalware, []byte("0.0.0.0 malware.test\n||doc.test^$doc\n"))
	ix := b.Build()
	stats := map[string]ThreatListStats{"phishing-filter": st1, "urlhaus": st2}
	raw := ix.Encode("v1|fp", stats)

	meta, err := DecodeThreatMeta(raw)
	if err != nil || meta != "v1|fp" {
		t.Fatalf("DecodeThreatMeta = %q, %v", meta, err)
	}
	got, gotMeta, gotStats, err := DecodeThreatIndex(raw)
	if err != nil || gotMeta != "v1|fp" {
		t.Fatalf("DecodeThreatIndex: %v (meta %q)", err, gotMeta)
	}
	if got.Stats().Hosts != ix.Stats().Hosts || got.Stats().URLs != ix.Stats().URLs {
		t.Fatalf("stats mismatch: got %+v want %+v", got.Stats(), ix.Stats())
	}
	if gotStats["phishing-filter"].URLs != 1 || gotStats["urlhaus"].Hosts != 2 {
		t.Errorf("per-list stats: %+v", gotStats)
	}
	for _, u := range []string{"https://sub.phish.test/", "https://shared.test/bad/login?x=1", "https://malware.test/a.js"} {
		if !threatMatches(got, u, false) {
			t.Errorf("decoded index missed %s", u)
		}
	}
	if !threatMatches(got, "https://doc.test/", true) || threatMatches(got, "https://doc.test/x.js", false) {
		t.Error("decoded index lost $doc scope")
	}

	// Corrupt byte -> CRC failure.
	bad := append([]byte(nil), raw...)
	bad[len(bad)-5] ^= 0xff
	if _, _, _, err := DecodeThreatIndex(bad); err != ErrBadCache {
		t.Errorf("corrupt CRC: got %v, want ErrBadCache", err)
	}

	// Truncated data.
	if _, _, _, err := DecodeThreatIndex(raw[:12]); err != ErrBadCache {
		t.Errorf("truncated: got %v, want ErrBadCache", err)
	}

	// Valid CRC but unsorted keys must be rejected.
	badIx := &ThreatIndex{
		lists: []threatListRef{{id: "x", cat: ThreatDeceptive}},
		hosts: hashSet{keys: []uint64{10, 5}, vals: []uint16{tvHost, tvHost}},
	}
	if _, _, _, err := DecodeThreatIndex(badIx.Encode("m", nil)); err != ErrBadCache {
		t.Errorf("unsorted keys: got %v, want ErrBadCache", err)
	}

	// Valid CRC but out-of-range list index must be rejected.
	badListIx := &ThreatIndex{
		lists: []threatListRef{{id: "x", cat: ThreatDeceptive}},
		hosts: hashSet{keys: []uint64{10}, vals: []uint16{tvHost | 1}},
	}
	if _, _, _, err := DecodeThreatIndex(badListIx.Encode("m", nil)); err != ErrBadCache {
		t.Errorf("out-of-range list index: got %v, want ErrBadCache", err)
	}

	// Valid CRC with trailing garbage bytes must be rejected.
	trailing := append([]byte(nil), raw[:len(raw)-4]...)
	trailing = append(trailing, 0xaa)
	trailing = binary.LittleEndian.AppendUint32(trailing, crc32.ChecksumIEEE(trailing))
	if _, _, _, err := DecodeThreatIndex(trailing); err != ErrBadCache {
		t.Errorf("trailing bytes: got %v, want ErrBadCache", err)
	}
}

// TestThreatCacheImmediateOnStartup verifies that after a Service saves
// threats.bin, a fresh Service (and a ReadOnlyDir private Service) loads
// the ThreatIndex synchronously in New() with immediate protection.
func TestThreatCacheImmediateOnStartup(t *testing.T) {
	dir := t.TempDir()
	ff := newFake()
	ff.body[listURL("urlhaus")] = "# Title: hosts\n0.0.0.0 malware.test\n||files.test/evil.bin^\n"
	pol := Policy{Enabled: true, Lists: []string{"urlhaus"}}
	s := New(Options{Dir: dir, Fetch: ff.fetch, Policy: &pol})
	ctx, cancel := context.WithCancel(context.Background())
	s.Start(ctx)
	waitFor(t, "built", func() bool { return !s.ThreatIndex().Empty() })
	cancel()
	s.Close()

	cachePath := filepath.Join(dir, threatCacheFile)
	if _, err := os.Stat(cachePath); err != nil {
		t.Fatalf("threats.bin not written: %v", err)
	}

	// New Service must load synchronously in New() before any goroutine runs.
	s2 := New(Options{Dir: dir, Policy: &pol})
	defer s2.Close()
	if s2.ThreatIndex().Empty() {
		t.Fatal("ThreatIndex not loaded synchronously from threats.bin")
	}
	if m, ok := s2.ThreatFor(mustURL("https://malware.test/")); !ok || m.Category != ThreatMalware {
		t.Errorf("ThreatFor after cache load = %+v, %v", m, ok)
	}
	if st := s2.ThreatStatus(); st.Lists["urlhaus"].Hosts != 1 || st.Lists["urlhaus"].URLs != 1 {
		t.Errorf("ThreatStatus after cache load = %+v", st)
	}

	// Private window (ReadOnlyDir) also gets immediate protection from threats.bin.
	priv := New(Options{ReadOnlyDir: dir, Policy: &pol})
	defer priv.Close()
	if priv.ThreatIndex().Empty() {
		t.Fatal("private Service did not load ThreatIndex synchronously from threats.bin")
	}
	if _, ok := priv.ThreatFor(mustURL("https://files.test/evil.bin")); !ok {
		t.Error("private Service missed cached host+path entry")
	}

	// Corrupting threats.bin falls back cleanly to rebuilding from the stored list.
	if err := os.WriteFile(cachePath, []byte("corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	s3 := New(Options{Dir: dir, Policy: &pol})
	defer s3.Close()
	waitFor(t, "rebuilt after corrupt cache", func() bool { return !s3.ThreatIndex().Empty() })
	if _, ok := s3.ThreatFor(mustURL("https://malware.test/")); !ok {
		t.Error("fallback rebuild missed entry")
	}
}
