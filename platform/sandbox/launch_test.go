//go:build (linux && !android && !nogpu) || (darwin && !ios && !nogpu) || (windows && !nogpu)

package sandbox

// Launch tests shared by every system with sandboxed helpers: the same
// role and checks run on Linux, macOS and Windows.

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"browser/gfx/text"
	"browser/platform/helper"
)

func TestMain(m *testing.M) {
	// sbtest answers "open:PATH" with ok or denied, "echo:X" with X, and
	// exits on "crash".
	Register("sbtest", Role{Main: func(c *Child) {
		if err := c.Ready(nil); err != nil {
			c.Fail(err)
		}
		buf := make([]byte, MaxMsg)
		for {
			n, err := c.Conn.ReadMsg(buf)
			if err != nil {
				return
			}
			msg := string(buf[:n])
			var reply []byte
			switch {
			case msg == "crash":
				os.Exit(7)
			case strings.HasPrefix(msg, "echo:"):
				reply = buf[5:n]
			case strings.HasPrefix(msg, "open:"):
				// Regular files must also read (a sandbox may allow
				// the open but not the read); devices only open (a
				// read can block).
				reply = []byte("ok")
				if f, err := os.Open(msg[5:]); err != nil {
					reply = []byte("denied")
				} else {
					var b [1]byte
					if st, err := f.Stat(); err == nil && st.Mode().IsRegular() {
						if _, err := f.Read(b[:]); err != nil {
							reply = []byte("denied")
						}
					}
					f.Close()
				}
			}
			if c.Conn.WriteMsg(reply) != nil {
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

func skipUnavailable(t *testing.T) {
	t.Helper()
	if _, why := helper.Available(false); why != "" {
		t.Skip(why)
	}
}

func launch(t *testing.T, caps Cap) *Process {
	t.Helper()
	skipUnavailable(t)
	p, err := Launch("sbtest", Profile{Caps: caps}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	if st := p.Strength(); st.Level != Full || st.Detail == "" {
		t.Fatalf("strength %+v", st)
	}
	t.Logf("%s sandbox: %s", runtime.GOOS, p.Strength().Detail)
	return p
}

func ask(t *testing.T, p *Process, msg []byte) []byte {
	t.Helper()
	if err := p.Conn.WriteMsg(msg); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, MaxMsg)
	n, err := p.Conn.ReadMsg(buf)
	if err != nil {
		t.Fatal(err)
	}
	return buf[:n]
}

func canOpen(t *testing.T, p *Process, path string) bool {
	t.Helper()
	return string(ask(t, p, []byte("open:"+path))) == "ok"
}

// someFont returns a font file from the system font directories.
func someFont(t *testing.T) string {
	t.Helper()
	for _, dir := range fontDirsForTest() {
		var found string
		walk(dir, 3, func(p string) bool {
			switch strings.ToLower(filepath.Ext(p)) {
			case ".ttf", ".otf", ".ttc":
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

func fontDirsForTest() []string {
	var out []string
	for _, d := range text.DefaultFontDirs() {
		if m, _ := filepath.Glob(d); len(m) > 0 {
			out = append(out, m...)
		}
	}
	return out
}

func walk(dir string, depth int, fn func(string) bool) bool {
	ents, err := os.ReadDir(dir)
	if err != nil || depth < 0 {
		return true
	}
	for _, e := range ents {
		p := filepath.Join(dir, e.Name())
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

func TestLaunchEcho(t *testing.T) {
	p := launch(t, ReadFonts)
	if err := p.Conn.WriteMsg(nil); err == nil {
		t.Fatal("empty message accepted")
	}
	for _, n := range []int{1, 4096, MaxMsg - 5} {
		msg := append([]byte("echo:"), make([]byte, n)...)
		for i := range msg[5:] {
			msg[5+i] = byte(i)
		}
		if got := ask(t, p, msg); string(got) != string(msg[5:]) {
			t.Fatalf("echo of %d bytes: got %d bytes", n, len(got))
		}
	}
}

func TestLaunchFiles(t *testing.T) {
	font := someFont(t)
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := launch(t, ReadFonts)
	if !canOpen(t, p, font) {
		t.Errorf("font %s not readable with ReadFonts", font)
	}
	if canOpen(t, p, secret) {
		t.Errorf("%s readable in the sandbox", secret)
	}
	if home, err := os.UserHomeDir(); err == nil {
		for _, f := range []string{".bashrc", ".zshrc", ".ssh/known_hosts", "NTUSER.DAT"} {
			path := filepath.Join(home, f)
			if _, err := os.Stat(path); err == nil && canOpen(t, p, path) {
				t.Errorf("%s readable in the sandbox", path)
			}
		}
	}
	if runtime.GOOS == "darwin" {
		// macOS fonts are outside the base profile: only ReadFonts opens them.
		q := launch(t, 0)
		if canOpen(t, q, font) {
			t.Errorf("font %s readable without ReadFonts", font)
		}
	}
}

func TestLaunchCrash(t *testing.T) {
	p := launch(t, 0)
	p.Conn.WriteMsg([]byte("crash"))
	<-p.Done()
	if st := p.ExitState(); st == nil || st.Success() {
		t.Fatalf("exit state %v", st)
	}
}

func TestUnsupportedCap(t *testing.T) {
	bad := []Cap{VideoDecode, VideoEncode}
	if runtime.GOOS == "darwin" {
		bad = append(bad, GPU)
	}
	for _, c := range bad {
		if _, err := Launch("sbtest", Profile{Caps: c}, nil); !errors.Is(err, ErrCapUnsupported) {
			t.Errorf("%v not refused: %v", c, err)
		}
	}
}

// The child's inherited connection must survive a GC between wrapping it
// and sending Ready.
func TestReadyAfterGC(t *testing.T) {
	skipUnavailable(t)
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
