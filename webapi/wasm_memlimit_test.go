package webapi

import (
	"testing"
	"time"

	"browser/dom"
)

// EXEC-03: WebAssembly linear memory is accounted as external memory on
// the owning js.Runtime so JS heap + Wasm memory share one per-runtime limit.
func TestWasmMemoryCountedInRuntimeLimit(t *testing.T) {
	doc := dom.NewDocument()
	doc.URL = "https://example.test/"
	// 8 MiB per-runtime memory limit (128 Wasm pages).
	w := NewWindow(&minHost{doc: doc, now: time.Now()}, Options{MemoryLimit: 8 << 20})
	defer w.Close()

	// Allocating 64 pages (4 MiB) succeeds and shows up in ExternalMemory().
	res, err := w.Eval(`(() => {
		window._m = new WebAssembly.Memory({ initial: 64, maximum: 112 });
		return window._m.buffer.byteLength;
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	if w.toStr(res) != "4194304" {
		t.Fatalf("initial byteLength = %q, want 4194304", w.toStr(res))
	}
	if got := w.rt.ExternalMemory(); got != 4<<20 {
		t.Fatalf("rt.ExternalMemory() = %d, want %d", got, 4<<20)
	}

	// Growing by another 96 pages (6 MiB, total 10 MiB > 8 MiB limit) throws RangeError.
	res, err = w.Eval(`(() => {
		try {
			window._m.grow(96);
			return 'ok';
		} catch (e) {
			return e.name;
		}
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	if w.toStr(res) != "RangeError" {
		t.Fatalf("grow past runtime limit returned %q, want RangeError", w.toStr(res))
	}

	// Growing by 32 pages (2 MiB, total 6 MiB <= 8 MiB) reserves 7 MiB of backing capacity.
	res, err = w.Eval(`window._m.grow(32)`)
	if err != nil {
		t.Fatal(err)
	}
	if w.toStr(res) != "64" {
		t.Fatalf("grow(32) returned %q, want 64", w.toStr(res))
	}
	if got := w.rt.ExternalMemory(); got != 7<<20 {
		t.Fatalf("rt.ExternalMemory() after grow = %d, want %d", got, 7<<20)
	}

	// Constructing a second Memory for 4 MiB (total 10 MiB > 8 MiB) throws RangeError.
	res, err = w.Eval(`(() => {
		try {
			new WebAssembly.Memory({ initial: 64 });
			return 'ok';
		} catch (e) {
			return e.name;
		}
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	if w.toStr(res) != "RangeError" {
		t.Fatalf("second Memory past runtime limit returned %q, want RangeError", w.toStr(res))
	}
}
