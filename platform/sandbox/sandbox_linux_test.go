//go:build linux && !android && !nogpu

package sandbox

import (
	"errors"
	"net"
	"os"
	"syscall"
	"testing"

	gpusandbox "browser/platform/gpu/sandbox"
)

func TestFontsOnly(t *testing.T) {
	font := someFont(t)
	p := launch(t, ReadFonts)
	if !canOpen(t, p, font) {
		t.Error("font file not readable with ReadFonts")
	}
	home, _ := os.UserHomeDir()
	if canOpen(t, p, home+"/.bashrc") || canOpen(t, p, "/etc/passwd") {
		t.Error("files beyond fonts readable")
	}
	// System fonts under /usr are in every helper's base; the font
	// configuration outside it is what ReadFonts adds.
	const conf = "/etc/fonts/fonts.conf"
	if _, err := os.Stat(conf); err != nil {
		return
	}
	if !canOpen(t, p, conf) {
		t.Error(conf + " not readable with ReadFonts")
	}
	q := launch(t, 0)
	if canOpen(t, q, conf) {
		t.Error(conf + " readable without ReadFonts")
	}
}

func TestGPUCap(t *testing.T) {
	d, err := gpusandbox.Detect("")
	if err != nil || d.RenderNode == "" {
		t.Skip("no GPU render node")
	}
	p := launch(t, ReadFonts|GPU)
	if !canOpen(t, p, d.RenderNode) {
		t.Errorf("%s not reachable with GPU", d.RenderNode)
	}
	q := launch(t, ReadFonts)
	if canOpen(t, q, d.RenderNode) {
		t.Errorf("%s reachable without GPU", d.RenderNode)
	}
}

func TestPacketTruncation(t *testing.T) {
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_SEQPACKET|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	conn := func(fd int) packetConn {
		c, err := net.FileConn(os.NewFile(uintptr(fd), "sp"))
		if err != nil {
			t.Fatal(err)
		}
		return packetConn{c: c.(*net.UnixConn)}
	}
	a, b := conn(fds[0]), conn(fds[1])
	defer a.Close()
	defer b.Close()
	if err := a.WriteMsg(make([]byte, 100)); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ReadMsg(make([]byte, 10)); !errors.Is(err, errMsgSize) {
		t.Fatal("truncated packet accepted:", err)
	}
	// The untrusted peer is cut off, as with a bad length on a stream.
	if _, err := b.ReadMsg(make([]byte, 10)); err == nil {
		t.Fatal("connection still open after a truncated packet")
	}
}
