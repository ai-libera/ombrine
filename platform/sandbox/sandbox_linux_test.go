//go:build linux && !android && !nogpu

package sandbox

import (
	"errors"
	"net"
	"os"
	"runtime"
	"syscall"
	"testing"

	gpusandbox "browser/platform/gpu/sandbox"
	"browser/platform/helper"
)

func TestMain(m *testing.M) {
	Register("sbtest", Role{Main: func(c *Child) {
		if err := c.Ready(nil); err != nil {
			c.Fail(err)
		}
		buf := make([]byte, 4096)
		for {
			n, err := c.Conn.ReadMsg(buf)
			if err != nil {
				return
			}
			// Each message is a path: answer whether it can be opened.
			reply := "ok"
			if f, err := os.OpenFile(string(buf[:n]), os.O_RDONLY, 0); err != nil {
				reply = "denied"
			} else {
				f.Close()
			}
			if c.Conn.WriteMsg([]byte(reply)) != nil {
				return
			}
		}
	}})
	Register("sbgc", Role{Main: func(c *Child) {
		runtime.GC()
		runtime.GC()
		if err := c.Ready(nil); err != nil {
			c.Fail(err)
		}
		buf := make([]byte, 16)
		c.Conn.ReadMsg(buf)
	}})
	RunIfChild()
	os.Exit(m.Run())
}

func launch(t *testing.T, caps Cap) *Process {
	t.Helper()
	if _, why := helper.Available(false); why != "" {
		t.Skip(why)
	}
	p, err := Launch("sbtest", Profile{Caps: caps}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	if st := p.Strength(); st.Level != Full || st.Detail == "" {
		t.Fatalf("strength %+v", st)
	}
	return p
}

func canOpen(t *testing.T, p *Process, path string) bool {
	t.Helper()
	if err := p.Conn.WriteMsg([]byte(path)); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 16)
	n, err := p.Conn.ReadMsg(buf)
	if err != nil {
		t.Fatal(err)
	}
	return string(buf[:n]) == "ok"
}

func someFont(t *testing.T) string {
	for _, dir := range []string{"/usr/share/fonts"} {
		var found string
		walk(dir, 3, func(p string) bool {
			if n := len(p); n > 4 && (p[n-4:] == ".ttf" || p[n-4:] == ".otf") {
				found = p
				return false
			}
			return true
		})
		if found != "" {
			return found
		}
	}
	t.Skip("no font file")
	return ""
}

func walk(dir string, depth int, fn func(string) bool) bool {
	ents, err := os.ReadDir(dir)
	if err != nil || depth < 0 {
		return true
	}
	for _, e := range ents {
		p := dir + "/" + e.Name()
		if e.IsDir() {
			if !walk(p, depth-1, fn) {
				return false
			}
		} else if !fn(p) {
			return false
		}
	}
	return true
}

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

func TestUnsupportedCap(t *testing.T) {
	if _, err := Launch("sbtest", Profile{Caps: VideoDecode}, nil); !errors.Is(err, ErrCapUnsupported) {
		t.Fatal("video capability not refused:", err)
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

// The child's inherited socket must survive a GC between wrapping it and
// sending Ready (a dropped *os.File would close it).
func TestReadyAfterGC(t *testing.T) {
	if _, why := helper.Available(false); why != "" {
		t.Skip(why)
	}
	p, err := Launch("sbgc", Profile{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	p.Close()
}

func TestTestReducedNeedsExplicitLevel(t *testing.T) {
	if _, err := Launch("sbtest", Profile{TestReduced: true}, nil); !errors.Is(err, ErrWeak) {
		t.Fatal("TestReduced honoured with the default (full) requirement:", err)
	}
}
