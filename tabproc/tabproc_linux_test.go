//go:build linux && !android && !nogpu

package tabproc

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"

	"browser/gfx/text"
	"browser/platform/helper"
	"browser/platform/sandbox"
)

func TestMain(m *testing.M) {
	SetMain(echo)
	if helper.IsInvocation() {
		f, err := helper.ParseFlags(os.Args[2:])
		if err == nil && f.Test && f.Home == "/no-main" {
			SetMain(nil)
		}
	}
	sandbox.RunIfChild()
	os.Exit(m.Run())
}

func echo(c *sandbox.Child) {
	s, shm := c.Stage2(), c.Shm
	if err := c.Ready(nil); err != nil {
		c.Fail(err)
	}
	b := make([]byte, 4096)
	for {
		n, err := c.Conn.ReadMsg(b)
		if err != nil {
			return
		}
		out := b[:n]
		switch string(out) {
		case "crash":
			os.Exit(7)
		case "stuck":
			select {}
		case "probe":
			out = nil
			for _, r := range s.Probes() {
				out = binary.LittleEndian.AppendUint32(out, r)
			}
		case "profile":
			_, err := os.ReadFile(filepath.Join(s.Flags.Home, "profile", "secret"))
			if err == nil {
				os.Exit(13)
			}
			out = []byte("denied")
		case "connect":
			// A real TCP connect attempt: the socket itself must be refused.
			fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM, 0)
			if err == nil {
				err = syscall.Connect(fd, &syscall.SockaddrInet4{Port: 80, Addr: [4]byte{127, 0, 0, 1}})
				syscall.Close(fd)
			}
			out = []byte(fmt.Sprint(err))
		case "ipv6":
			fd, err := syscall.Socket(syscall.AF_INET6, syscall.SOCK_STREAM, 0)
			if err == nil {
				syscall.Close(fd)
			}
			out = []byte(fmt.Sprint(err))
		case "work":
			done := make(chan bool)
			go func() { time.Sleep(time.Millisecond); done <- true }()
			<-done
			runtime.GC()
			loc, err := time.LoadLocation("Europe/Paris")
			db := text.NewFontDB()
			face := db.Match([]string{"sans-serif"}, 400, 0, 100)
			if face == nil {
				os.Exit(11)
			}
			fontRead := false
			stop := errors.New("stop")
			visited := 0
			for _, dir := range text.DefaultFontDirs() {
				filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
					visited++
					if visited > 4096 {
						return stop
					}
					if err != nil || d.IsDir() {
						return nil
					}
					if filepath.Ext(path) != ".ttf" && filepath.Ext(path) != ".otf" {
						return nil
					}
					f, err := os.Open(path)
					if err == nil {
						var b [4]byte
						n, _ := f.Read(b[:])
						f.Close()
						fontRead = n == 4
					}
					if fontRead {
						return stop
					}
					return nil
				})
				if fontRead {
					break
				}
			}
			if !fontRead {
				os.Exit(14)
			}
			families := db.Families()
			if len(families) == 0 {
				os.Exit(12)
			}
			out = []byte(fmt.Sprintf("cpu=%d zone=%v err=%v dirs=%v", runtime.NumCPU(), loc, err, text.DefaultFontDirs()))
		case "shm":
			shm[0] = 42
			out = []byte("ok")
		}
		if err := c.Conn.WriteMsg(out); err != nil {
			return
		}
	}
}

func start(t *testing.T, level sandbox.Level) *Proc {
	t.Helper()
	if _, why := helper.Available(level == sandbox.Reduced); why != "" {
		t.Skip(why)
	}
	p, err := Spawn(SpawnOptions{Require: level, TestReduced: level == sandbox.Reduced, ShmSize: 4096, Test: &helper.TestOptions{Home: os.Getenv("HOME"), BrowserPID: os.Getpid()}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

func exchange(t *testing.T, p *Proc, msg string) []byte {
	t.Helper()
	timer := time.AfterFunc(5*time.Second, func() { p.Conn.Close() })
	defer timer.Stop()
	if err := p.Conn.WriteMsg([]byte(msg)); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 4096)
	n, err := p.Conn.ReadMsg(b)
	if err != nil {
		t.Fatal(err)
	}
	return b[:n]
}

func TestRole(t *testing.T) {
	for _, level := range []sandbox.Level{sandbox.Full, sandbox.Reduced} {
		t.Run(level.String(), func(t *testing.T) {
			p := start(t, level)
			if st := p.Strength(); st.Level != level || st.Detail == "" {
				t.Fatalf("strength %+v for %v", st, level)
			}
			if string(exchange(t, p, "hello")) != "hello" {
				t.Fatal("echo")
			}
			exchange(t, p, "shm")
			if p.Shm[0] != 42 {
				t.Fatal("mapping")
			}
			b := exchange(t, p, "probe")
			var res []uint32
			for i := 0; i+4 <= len(b); i += 4 {
				res = append(res, binary.LittleEndian.Uint32(b[i:]))
			}
			if bad := helper.CheckProbes(res); len(bad) > 0 {
				t.Fatal(bad)
			}
			if string(exchange(t, p, "ipv6")) != "permission denied" {
				t.Fatal("IPv6 allowed")
			}
			if string(exchange(t, p, "profile")) != "denied" {
				t.Fatal("profile read")
			}
			if string(exchange(t, p, "connect")) != "permission denied" {
				t.Fatal("connect allowed")
			}
			t.Log(string(exchange(t, p, "work")))
		})
	}
}

func TestDeath(t *testing.T) {
	for _, msg := range []string{"crash", "stuck"} {
		t.Run(msg, func(t *testing.T) {
			p := start(t, sandbox.Full)
			p.Conn.WriteMsg([]byte(msg))
			if msg == "stuck" {
				p.Kill()
			}
			select {
			case <-p.Done():
				if p.ExitState() == nil || p.ExitState().Success() {
					t.Fatal("exit state")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("not reaped")
			}
		})
	}
}

func TestOptions(t *testing.T) {
	for _, o := range []SpawnOptions{{ShmSize: -1}, {ShmSize: 1}, {ShmSize: helper.MaxShm + 4096}, {Caps: sandbox.VideoDecode}, {Caps: 0x80}} {
		if p, err := Spawn(o); err == nil {
			p.Close()
			t.Fatalf("accepted invalid options %+v", o)
		}
	}
}

func TestBadDescriptors(t *testing.T) {
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	flags := helper.Flags{Role: Role, Stage: 1, Shm: 4096}
	p, err := os.StartProcess("/proc/self/exe", append([]string{"test", helper.Marker}, flags.Args()...), &os.ProcAttr{Env: []string{}, Files: []*os.File{f, f, f, f, f}})
	if err != nil {
		t.Fatal(err)
	}
	st, err := p.Wait()
	if err != nil || st.ExitCode() != 2 {
		t.Fatal(st, err)
	}
}

func TestForbidden(t *testing.T) {
	if _, why := helper.Available(false); why != "" {
		t.Skip(why)
	}
	// Spawn hides how a failed start ended, so go through platform/helper:
	// only death by SIGSYS proves seccomp stopped the call (an exec that
	// succeeded, or a ptrace that failed with an errno, would end the
	// start-up too).
	for _, call := range []string{"exec", "ptrace"} {
		t.Run(call, func(t *testing.T) {
			p, err := helper.Spawn(helper.SpawnOptions{Role: Role, Mode: helper.ModeFull, ShmSize: 4096, Test: &helper.TestOptions{Forbid: call}})
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				p.Kill()
				<-p.Done()
				p.Conn.Close()
				p.Unmap()
			}()
			p.WaitReady(10*time.Second, nil)
			select {
			case <-p.Done():
			case <-time.After(5 * time.Second):
				t.Fatal("tab process survived the forbidden call")
			}
			ws, ok := p.ExitState().Sys().(syscall.WaitStatus)
			if !ok || !ws.Signaled() || ws.Signal() != syscall.SIGSYS {
				t.Errorf("%s: exit %v, want SIGSYS", call, p.ExitState())
			}
		})
	}
}

func TestMissingMain(t *testing.T) {
	if _, why := helper.Available(false); why != "" {
		t.Skip(why)
	}
	p, err := Spawn(SpawnOptions{ShmSize: 4096, Test: &helper.TestOptions{Home: "/no-main"}})
	if err == nil {
		p.Close()
		t.Fatal("missing main accepted")
	}
}

func TestProfile(t *testing.T) {
	if _, why := helper.Available(false); why != "" {
		t.Skip(why)
	}
	home := t.TempDir()
	if err := os.Mkdir(filepath.Join(home, "profile"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "profile", "secret"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := Spawn(SpawnOptions{ShmSize: 4096, Test: &helper.TestOptions{Home: home}})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if string(exchange(t, p, "profile")) != "denied" {
		t.Fatal("profile readable")
	}
}
