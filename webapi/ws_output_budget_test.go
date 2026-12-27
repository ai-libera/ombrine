package webapi

import (
	"errors"
	"math/rand/v2"
	"testing"

	"browser/netload"
)

func TestWSOutputGrowthBudget(t *testing.T) {
	nb := newNetBudget()
	b := wsDeflateBuffer{nb: nb}
	defer b.release()
	if _, err := b.Write(make([]byte, 256)); err != nil {
		t.Fatal(err)
	}
	nb.limit = 512 // replacement fits by itself but not alongside the old bytes
	if _, err := b.Write([]byte{1}); !errors.Is(err, errWSDeflateBudget) || nb.held != 256 || b.Cap() != 256 {
		t.Fatalf("growth: err=%v held=%d capacity=%d", err, nb.held, b.Cap())
	}
	nb.limit = 1024
	if _, err := b.Write([]byte{1}); err != nil || nb.held != int64(b.Cap()) {
		t.Fatalf("replacement: err=%v held=%d capacity=%d", err, nb.held, b.Cap())
	}
	b.release()
	if nb.held != 0 {
		t.Fatalf("held=%d", nb.held)
	}
}

func TestWSOutputBudget(t *testing.T) {
	payload := make([]byte, 512<<10)
	rng := rand.New(rand.NewPCG(1, 2))
	for i := range payload {
		payload[i] = byte(rng.Uint32())
	}
	for _, cfg := range []netload.WebSocketDeflate{
		{Enabled: true}, {Enabled: true, ClientNoContextTakeover: true}, {Enabled: true, ClientMaxWindowBits: 12},
	} {
		for _, limit := range []int64{4096, 4 << 20} {
			nb := newNetBudget()
			nb.limit = limit
			d := newWSDeflater(cfg)
			d.buf.nb = nb
			_, err := d.compress(payload)
			if limit == 4096 {
				if !errors.Is(err, errWSDeflateBudget) {
					t.Fatalf("cfg=%+v err=%v", cfg, err)
				}
			} else if err != nil || d.buf.Cap() <= wsDeflateMaxScratch {
				t.Fatalf("cfg=%+v err=%v cap=%d", cfg, err, d.buf.Cap())
			}
			if nb.held != int64(d.buf.Cap()) || nb.held > limit {
				t.Fatalf("held=%d cap=%d", nb.held, d.buf.Cap())
			}
			d.trimScratch()
			if err == nil && nb.held != 0 {
				t.Fatalf("oversized scratch retained: %d", nb.held)
			}
			d.buf.release()
			if nb.held != 0 {
				t.Fatalf("held after release: %d", nb.held)
			}
		}
	}
}
