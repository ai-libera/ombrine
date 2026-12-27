package profile

import "testing"

func TestInspectIDBPartition(t *testing.T) {
	dir := t.TempDir()
	p := open(t, dir)
	a := StorageKey{"https://one.test", "https://shop.test"}
	b := StorageKey{"https://two.test", a.Origin}
	store := "s"
	for key, value := range map[StorageKey]string{a: "first", b: "second"} {
		if _, _, err := idbPut(t, p.StorageBucket(key).IndexedDB(), "inks", []byte(value), false); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.Flush(); err != nil {
		t.Fatal(err)
	}
	check := func(p *Profile, key StorageKey, want string) {
		t.Helper()
		p.sm.mu.Lock()
		bucket := p.sm.buckets[key]
		used, usage := bucket.lastUsed, bucket.usage
		p.sm.mu.Unlock()
		r := p.InspectIDB(key, "inks", &store)
		if !r.StoreFound || len(r.Records) != 1 || string(r.Records[0].Value) != want {
			t.Fatalf("wrong partition: %+v", r)
		}
		bucket.ioMu.Lock()
		busy := p.InspectIDB(key, "inks", &store)
		bucket.ioMu.Unlock()
		if !busy.Busy || busy.Available {
			t.Error("could read while wiping")
		}
		if unknown := p.InspectIDB(StorageKey{"https://other.test", key.Origin}, "inks", &store); unknown.Available {
			t.Error("fell back to another partition")
		}
		p.sm.mu.Lock()
		defer p.sm.mu.Unlock()
		if !bucket.lastUsed.Equal(used) || bucket.usage != usage || p.sm.dirty[bucket] || len(p.sm.buckets) != 2 {
			t.Fatal("inspection touched eviction or usage accounting")
		}
	}
	check(p, a, "first")
	check(p, b, "second")
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	if r := p.InspectIDB(a, "inks", &store); r.Available {
		t.Error("read closed profile")
	}
	p = open(t, dir)
	defer p.Close()
	if r := p.InspectIDB(a, "inks", &store); r.Available {
		t.Error("cold read opened an unlisted database")
	}
	p.InspectStorage(a, false)
	check(p, a, "first")
	p.ClearOriginData(a.Origin)
	if r := p.InspectIDB(a, "inks", &store); r.Available {
		t.Error("returned stale records after a wipe")
	}
}
