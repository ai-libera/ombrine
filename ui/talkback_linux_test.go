package ui

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"browser/platform"
	"browser/platform/android"
)

const talkBackVersion = 2

func TestTalkBackEditors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, `<!doctype html><meta name=viewport content="width=device-width">
 <input aria-label="City" autofocus value="hello">
 <input aria-label="Pass" type=password oninput="if(this.value=='test123')document.title='Edited'">`)
	}))
	defer srv.Close()
	pair, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	f := os.NewFile(uintptr(pair[1]), "shell")
	shell, err := net.FileConn(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	defer shell.Close()
	words := func(v ...uint32) []byte {
		var p []byte
		for _, x := range v {
			p = binary.BigEndian.AppendUint32(p, x)
		}
		return p
	}
	send := func(typ uint32, p []byte) {
		shell.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if _, err := shell.Write(append(words(typ, 0, uint32(len(p))), p...)); err != nil {
			t.Fatal(err)
		}
	}
	send(1, words(1, 36, 0))
	send(2, words(1080, 2200, 420000, 1000, 0, 1080, 2200, 0, 0, 0, 0, 0, 1))
	win, err := android.OpenFD(pair[0], android.OpenOptions{InProcess: true, InitialScale: 2.625})
	if err != nil {
		t.Fatal(err)
	}
	ready := make(chan *Browser, 1)
	done := make(chan error, 1)
	go func() {
		done <- run(Config{Window: win, Home: srv.URL, Width: 1080, Height: 2200, Scripting: true, Quiet: true}, func(b *Browser) { ready <- b })
	}()
	var b *Browser
	select {
	case b = <-ready:
	case err := <-done:
		t.Fatal(err)
	case <-time.After(10 * time.Second):
		t.Fatal("startup timeout")
	}
	defer func() { win.Close(); <-done }()
	stop, err := platform.StartAccessibility(win, b.Hub(), platform.AccessibilityOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	send(23, words(talkBackVersion, 1))
	ids := map[string]uint32{}
	var focus uint32
	// Read the same deltas and editor requests as the Java shell.
	pump := func(limit time.Duration, until func(kind, flags uint32) bool) bool {
		shell.SetReadDeadline(time.Now().Add(limit))
		for {
			var hdr [12]byte
			if _, err := io.ReadFull(shell, hdr[:]); err != nil {
				if e, ok := err.(net.Error); ok && e.Timeout() {
					return false
				}
				t.Fatal(err)
			}
			u := binary.BigEndian.Uint32
			size := u(hdr[8:])
			if size > android.MaxPayload {
				t.Fatal("oversized message")
			}
			p := make([]byte, size)
			if _, err := io.ReadFull(shell, p); err != nil {
				t.Fatal(err)
			}
			switch u(hdr[:]) {
			case 103:
				send(12, p[:8])
			case 105:
				if until(u(p), u(p[8:])) {
					return true
				}
			case 119:
				if bytes.Contains(p, []byte("test123")) {
					t.Fatal("password exposed")
				}
				send(25, p[:8])
				focus = u(p[8:])
				p = p[16+4*u(p[12:]):]
				count := u(p)
				p = p[4:]
				str := func() string {
					n := u(p)
					v := string(p[4 : 4+n])
					p = p[4+n:]
					return v
				}
				for range count {
					id := u(p)
					p = p[8:]
					str()
					name := str()
					str()
					str()
					if strings.HasPrefix(name, "Address") {
						name = "URL"
					}
					ids[name] = id
					p = p[80:] // states through range values
				}
				if until(0, 0) {
					return true
				}
			}
		}
	}
	if !pump(10*time.Second, func(_, _ uint32) bool {
		return ids["City"] != 0 && focus == ids["City"] && ids["Pass"] != 0 && ids["URL"] != 0
	}) {
		t.Fatalf("missing editors %v focus %d", ids, focus)
	}
	click := func(name string, kind platform.TextInputKind) {
		send(24, words(talkBackVersion, 1, ids[name], 1, 0, 0, 0))
		if !pump(2*time.Second, func(k, f uint32) bool { return k == uint32(kind) && f&1 != 0 }) {
			t.Errorf("%s keyboard did not open", name)
		}
	}
	click("City", platform.TextInputText)
	pump(time.Second, func(_, _ uint32) bool { return false })
	click("City", platform.TextInputText)
	click("URL", platform.TextInputURL)
	click("Pass", platform.TextInputPassword)
	// DOM focus survives a return to the URL editor.
	click("URL", platform.TextInputURL)
	click("Pass", platform.TextInputPassword)
	send(5, append(words(1, 7), "test123"...))
	if !pump(3*time.Second, func(_, _ uint32) bool { return focus == ids["Pass"] && ids["Edited - Ombrine"] != 0 }) {
		t.Error("password field did not receive commit or focus")
	}
	checked := make(chan bool, 1)
	b.postUser(func() { checked <- b.addrFocus || strings.Contains(string(b.addr), "test123") })
	if <-checked {
		t.Error("address bar retained keyboard input")
	}
}
