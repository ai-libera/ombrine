//go:build linux || ios

package android

import "testing"

func TestDownloadActions(t *testing.T) {
	w := new(Window)
	if w.inProcessHost().Notifier == nil {
		t.Fatal("iOS missing local notifications")
	}
	var got string
	w.SetDownloadHandler(true, func(action uint32, id string) {
		if action == 2 {
			got = id
		}
	})
	for _, data := range [][]byte{nil, new(enc).u32(1).u32(2).b, new(enc).u32(0).u32(2).str("7").b, new(enc).u32(2).u32(2).str("7").b} {
		w.handle(msg{typ: sDownloadAction, p: data})
	}
	if got != "" {
		t.Fatal("malformed or cross-profile action")
	}
	w.handle(msg{typ: sDownloadAction, p: new(enc).u32(1).u32(2).str("7").b})
	if got != "7" {
		t.Fatal("missing cancel")
	}
	w.SetDownloadHandler(true, nil)
	w.handle(msg{typ: sDownloadAction, p: new(enc).u32(1).u32(2).str("8").b})
	if got != "7" {
		t.Fatal("action after detach")
	}
}

func TestDownloadOpenPrivateOnly(t *testing.T) {
	for _, cold := range []bool{false, true} {
		w := new(Window)
		open := func() { w.handle(msg{typ: sDownloadAction, p: new(enc).u32(0).u32(4).str("").b}) }
		if cold {
			open()
		}
		calls := 0
		w.SetDownloadHandler(true, func(code uint32, id string) {
			if code == 4 {
				calls++
			}
		})
		if !cold {
			open()
		}
		if calls != 1 || w.pendingDownloads {
			t.Errorf("cold=%v: opens=%d pending=%v", cold, calls, w.pendingDownloads)
		}
	}
}

func TestDownloadWakeOrdering(t *testing.T) {
	w := &Window{startingDownloads: true}
	var codes []uint32
	w.SetDownloadHandler(false, func(code uint32, id string) { codes = append(codes, code) })
	for _, code := range []uint32{5, 6} {
		w.handle(msg{typ: sDownloadAction, p: new(enc).u32(0).u32(code).str("").b})
	}
	if len(codes) != 1 || codes[0] != 5 {
		t.Fatalf("before network ready: %v", codes)
	}
	w.DownloadNetworkReady()
	if len(codes) != 2 || codes[1] != 6 {
		t.Fatalf("after network ready: %v", codes)
	}
}
