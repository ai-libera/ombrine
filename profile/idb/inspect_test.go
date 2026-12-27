package idb

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestInspectDatabaseCommitted(t *testing.T) {
	access, changed := 0, 0
	f := NewFactory(Options{OnAccess: func() { access++ }, OnChange: func() { changed++ }})
	defer f.Close()
	store := "samples"
	if got := f.InspectDatabase("inks", &store); got.Available || f.scanned || len(f.dbs) != 0 {
		t.Fatal("inspection initialized an empty factory")
	}
	c := open(t, f, "inks", 1, func(tx *Txn) {
		for _, name := range []string{store, ""} {
			if _, err := tx.CreateStore(name, KeyPath{}, false); err != nil {
				t.Fatal(err)
			}
		}
		if got := f.InspectDatabase("inks", &store); !got.Busy || got.Available || len(got.Stores) != 0 {
			t.Fatal("exposed uncommitted upgrade")
		}
	}).conn
	id := c.Schema().Store(store).ID
	write := func(n int, value string) *Txn {
		tx, _ := mustTx(t, c, []string{store}, ReadWrite)
		k := NumberKey(float64(n))
		if _, err := tx.Put(id, []byte(value), &k, false); err != nil {
			t.Fatal(err)
		}
		return tx
	}
	if err := write(6, "swatch").Commit(false); err != nil {
		t.Fatal(err)
	}
	tx := write(6, "pending")
	if got := f.InspectDatabase("inks", &store); !got.Busy || len(got.Records) != 0 {
		t.Fatal("exposed write transaction")
	}
	tx.Abort()
	ro, _ := mustTx(t, c, []string{store}, ReadOnly)
	if got := f.InspectDatabase("inks", nil); !got.Busy || got.Available {
		t.Fatal("read during transaction")
	}
	ro.Abort()
	c.Close()
	a, b := access, changed
	list := f.InspectDatabase("inks", nil)
	if !list.Available || list.StoreFound || list.Version != 1 || !slices.Equal(list.Stores, []string{"", store}) || len(list.Records) != 0 {
		t.Fatalf("store listing: %+v", list)
	}
	empty := ""
	if got := f.InspectDatabase("inks", &empty); !got.StoreFound || len(got.Records) != 0 {
		t.Fatal("confused empty and absent store names")
	}
	for i := 0; i < 2; i++ {
		got := f.InspectDatabase("inks", &store)
		if !got.Available || !got.StoreFound || got.Partial || len(got.Records) != 1 {
			t.Fatalf("expected one complete record: %+v", got)
		}
		r := got.Records[0]
		if !Equal(r.Key, NumberKey(6)) || string(r.Value) != "swatch" || r.Size != 6 || r.Omitted {
			t.Fatalf("unexpected record: %+v", r)
		}
		r.Value[0] = 'X'
	}
	if got := f.InspectDatabase("other", &store); got.Available || len(f.dbs) != 1 {
		t.Fatal("inspection created another database")
	}
	d := f.dbs["inks"]
	if a != access || b != changed || len(d.queue) != 0 || len(d.conns) != 0 || len(d.txs) != 0 {
		t.Fatal("inspection changed the database or generated callbacks")
	}
	d.schema.Stores[1].Name = store
	if got := f.InspectDatabase("inks", &store); got.Available || len(got.Records) > 0 {
		t.Fatal("accepted ambiguous store names")
	}
}

func TestInspectDatabaseBounds(t *testing.T) {
	f := NewFactory(Options{})
	defer f.Close()
	store := "s00"
	c := open(t, f, "inks", 1, func(tx *Txn) {
		for i := 0; i < 65; i++ {
			if _, err := tx.CreateStore(fmt.Sprintf("s%02d", i), KeyPath{}, false); err != nil {
				t.Fatal(err)
			}
		}
	}).conn
	id := c.Schema().Store(store).ID
	tx, _ := mustTx(t, c, []string{store}, ReadWrite)
	for i := 51; i >= 1; i-- {
		k := NumberKey(float64(i))
		v := []byte("ok")
		if i == 1 {
			v = make([]byte, 32<<10+1)
		} else if i <= 6 {
			v = make([]byte, 32<<10)
		}
		if _, err := tx.Put(id, v, &k, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(false); err != nil {
		t.Fatal(err)
	}
	c.Close()
	got := f.InspectDatabase("inks", &store)
	if !got.Partial || len(got.Stores) != 64 || !got.StoreFound || len(got.Records) != 50 {
		t.Fatalf("stores=%d rows=%d partial=%v", len(got.Stores), len(got.Records), got.Partial)
	}
	n := 0
	for i, r := range got.Records {
		if r.Key.Num != float64(i+1) || r.Omitted != (r.Value == nil) || r.Omitted != (i == 0 || i == 4 || i == 5) {
			t.Errorf("row %d: key=%v size=%d kept=%d omitted=%t", i, r.Key, r.Size, len(r.Value), r.Omitted)
		}
		n += len(r.Value)
	}
	if n > 112<<10 {
		t.Fatal("exceeded total record limit")
	}
	for _, name := range []string{"s64", "s00-missing", strings.Repeat("x", 513)} {
		if r := f.InspectDatabase("inks", &name); r.StoreFound || len(r.Records) > 0 {
			t.Fatal("resolved an unlisted store")
		}
	}
	f.mu.Lock()
	busy := f.InspectDatabase("inks", &store)
	f.mu.Unlock()
	if !busy.Busy || busy.Available {
		t.Fatal("locked factory should be busy")
	}
}
