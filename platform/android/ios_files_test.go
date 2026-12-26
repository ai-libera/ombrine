//go:build linux || ios

package android

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestIOSDownloadRequests(t *testing.T) {
	fd, shell := newSocketpairShell(t)
	c, err := dialFD(fd)
	if err != nil {
		t.Fatal(err)
	}
	defer c.shutdown()
	h := (&Window{c: c}).inProcessHost()
	if h.Publisher == nil || h.Opener == nil {
		t.Fatal("iOS requires both download publishing and opening")
	}
	go c.readLoop(func(m msg) { closeFDs(m.fds) })
	path := filepath.Join(t.TempDir(), "文.txt")
	if err := os.WriteFile(path, []byte("complete"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []uint32{reqDownload, reqOpenFile} {
		done := make(chan error, 1)
		go func() {
			if kind == reqDownload {
				done <- h.Publisher.PublishDownload(path, "文.txt", "text/plain")
			} else {
				done <- h.Opener.OpenFile(path)
			}
		}()
		m := shell.recv(gRequest)
		defer closeFDs(m.fds)
		d := newDec(m.p)
		id := d.u32()
		if d.u32() != kind || d.u32() != 0 || d.u32() != 2 || len(m.fds) != 1 {
			t.Fatalf("bad request for %d", kind)
		}
		name, mime := d.str(256), d.str(256)
		if kind == reqOpenFile {
			name, mime = mime, name
		}
		if !d.ok || name != "文.txt" || mime != "text/plain" {
			t.Fatalf("name %q, MIME %q", name, mime)
		}
		var buf [8]byte
		_, err := syscall.Read(m.fds[0], buf[:])
		if err != nil || string(buf[:]) != "complete" {
			t.Fatalf("file %q, error %v", buf, err)
		}
		shell.send(sReply, new(enc).u32(id).u32(replyOK).u32(0).b)
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no reply")
		}
	}
}
