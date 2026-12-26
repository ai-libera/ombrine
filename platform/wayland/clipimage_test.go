//go:build linux

package wayland

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"browser/platform/internal/ptypes"
)

func TestWaylandClipboardImageImplemented(t *testing.T) {
	s := newFakeServer(t, nil)
	var mu sync.Mutex
	var offered []string
	s.setOnRequest(func(r fakeReq) bool {
		if r.iface+"."+r.name == "wl_data_source.offer" {
			mu.Lock()
			offered = append(offered, r.args[0].s)
			mu.Unlock()
		}
		return false
	})
	win := openFake(t, s, 64, 48)
	kb := s.object("wl_keyboard")
	s.send(newMsg(kb, 1).u32(s.nextSerial()).u32(s.surf()).array(nil))
	waitEvent(t, win, "focus", func(e ptypes.Event) bool { _, ok := e.(ptypes.FocusEvent); return ok })

	if err := win.WriteClipboardImage(nil); err == nil {
		t.Fatal("nil image accepted")
	}
	if err := win.WriteClipboardImage([]byte{}); err == nil {
		t.Fatal("empty image accepted")
	}

	small := []byte("\x89PNG\r\n\x1a\nsmall-image-payload")
	big := bytes.Repeat([]byte{0x89, 'P', 'N', 'G', 0x00, 0xff}, 1<<17) // ~768 KiB
	for _, payload := range [][]byte{small, big} {
		mu.Lock()
		offered = nil
		mu.Unlock()
		cp := append([]byte(nil), payload...)
		if err := win.WriteClipboardImage(cp); err != nil {
			t.Fatalf("WriteClipboardImage(%d bytes): %v", len(payload), err)
		}
		// Mutating caller slice must not affect served bytes.
		cp[0] ^= 0xff
		if err := win.c.roundtrip(); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		gotMimes := append([]string(nil), offered...)
		mu.Unlock()
		s.mu.Lock()
		src := s.clipSrc
		s.mu.Unlock()
		if len(gotMimes) != 1 || gotMimes[0] != "image/png" {
			t.Fatalf("offered mimes = %v, want [image/png]", gotMimes)
		}
		// ReadClipboard while holding an image returns ErrClipboardEmpty.
		if _, err := win.ReadClipboard(); !errors.Is(err, ErrClipboardEmpty) {
			t.Fatalf("ReadClipboard while holding image: %v, want ErrClipboardEmpty", err)
		}
		// Requesting a non-image MIME type yields an empty closed pipe.
		var pText [2]int
		if err := syscall.Pipe2(pText[:], syscall.O_CLOEXEC); err != nil {
			t.Fatal(err)
		}
		s.send(newMsg(src, 1).str("text/plain").fd(pText[1]))
		syscall.Close(pText[1])
		if b, err := readFD(pText[0], 1024, time.Second); err != nil || len(b) != 0 {
			t.Fatalf("text/plain while holding image: %d bytes, %v", len(b), err)
		}
		// Requesting image/png delivers the exact bytes.
		var pImg [2]int
		if err := syscall.Pipe2(pImg[:], syscall.O_CLOEXEC); err != nil {
			t.Fatal(err)
		}
		s.send(newMsg(src, 1).str("image/png").fd(pImg[1]))
		syscall.Close(pImg[1])
		got, err := readFD(pImg[0], len(payload)+64, 3*time.Second)
		if err != nil {
			t.Fatalf("readFD image/png: %v", err)
		}
		if !bytes.Equal(got, payload) {
			t.Fatalf("received %d bytes (mismatch with %d-byte payload)", len(got), len(payload))
		}
	}

	// Hostile compositor sending a regular file fd must not be written to.
	f, err := os.Create(filepath.Join(t.TempDir(), "not-a-pipe"))
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	src := s.clipSrc
	s.mu.Unlock()
	s.send(newMsg(src, 1).str("image/png").fd(int(f.Fd())))
	if err := win.c.roundtrip(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(f); len(b) != 0 {
		t.Fatalf("wrote %d bytes to regular file fd", len(b))
	}
	f.Close()

	// Text write replaces the image.
	if err := win.WriteClipboard("text again"); err != nil {
		t.Fatal(err)
	}
	if got, err := win.ReadClipboard(); err != nil || got != "text again" {
		t.Fatalf("ReadClipboard after text = %q, %v", got, err)
	}
}
