//go:build linux && !android && !nogpu

package helper

import (
	"net"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestCloseExtraFDsKeepsRuntime runs closeExtraFDs in a child test
// process whose Go runtime already polls (timers, a socket pair), then
// keeps using timers and the network poller. Closing the runtime's
// epoll descriptor (the old behaviour) makes the child abort with
// "netpoll failed"; marking descriptors close-on-exec must not.
func TestCloseExtraFDsKeepsRuntime(t *testing.T) {
	runCloseFDsCase(t, "close_range")
}

// TestMarkExtraFDsCloexecProc exercises the /proc/self/fd + fcntl
// fallback directly (used on kernels without CLOSE_RANGE_CLOEXEC).
func TestMarkExtraFDsCloexecProc(t *testing.T) {
	runCloseFDsCase(t, "proc")
}

func runCloseFDsCase(t *testing.T, mode string) {
	t.Helper()
	if got := os.Getenv("BROWSER_TEST_CLOSEFDS_CHILD"); got != "" {
		closeFDsChild(got)
		return
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	testName := "^TestCloseExtraFDsKeepsRuntime$"
	if mode == "proc" {
		testName = "^TestMarkExtraFDsCloexecProc$"
	}
	p, err := os.StartProcess(os.Args[0], []string{os.Args[0], "-test.run=" + testName, "-test.count=1"}, &os.ProcAttr{
		Env:   append(os.Environ(), "BROWSER_TEST_CLOSEFDS_CHILD="+mode),
		Files: []*os.File{nil, w, w},
	})
	w.Close()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan []byte, 1)
	go func() {
		var out []byte
		buf := make([]byte, 4096)
		for len(out) < 1<<16 {
			n, err := r.Read(buf)
			out = append(out, buf[:n]...)
			if err != nil {
				break
			}
		}
		done <- out
	}()
	var st *os.ProcessState
	waited := make(chan struct{})
	go func() { st, _ = p.Wait(); close(waited) }()
	select {
	case <-waited:
	case <-time.After(60 * time.Second):
		p.Kill()
		<-waited
		t.Fatal("child timed out")
	}
	out := <-done
	if !st.Success() {
		t.Fatalf("child failed (%v):\n%s", st, out)
	}
}

func closeFDsChild(mode string) {
	// Make the runtime create its poller and use it before the call.
	a, b := net.Pipe()
	go func() { b.Write([]byte("x")); b.Close() }()
	buf := make([]byte, 1)
	a.Read(buf)
	a.Close()
	time.Sleep(5 * time.Millisecond)
	var fds [2]int
	if err := syscall.Pipe2(fds[:], 0); err != nil {
		os.Exit(4)
	}
	var err error
	if mode == "proc" {
		err = markExtraFDsCloexecProc(5)
	} else {
		err = closeExtraFDs(5)
	}
	if err != nil {
		os.Stderr.WriteString("closeExtraFDs error: " + err.Error() + "\n")
		os.Exit(9)
	}
	// The runtime's poller keeps working.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		os.Exit(6)
	}
	go func() {
		if c, err := ln.Accept(); err == nil {
			c.Write([]byte("y"))
			c.Close()
		}
	}()
	for i := 0; i < 20; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	c, err := net.DialTimeout("tcp", ln.Addr().String(), 5*time.Second)
	if err != nil {
		os.Exit(7)
	}
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.Read(buf); err != nil {
		os.Exit(8)
	}
	// The pipe is still open, now close-on-exec.
	for _, fd := range fds {
		fl, _, e := syscall.RawSyscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_GETFD, 0)
		if e != 0 || fl&syscall.FD_CLOEXEC == 0 {
			os.Stderr.WriteString("extra descriptor not close-on-exec\n")
			os.Exit(5)
		}
	}
	os.Exit(0)
}

// TestStage2RejectsInheritedFD verifies that stage 2 fails closed if a
// non-CLOEXEC descriptor above ShmFD is ever present at entry.
func TestStage2RejectsInheritedFD(t *testing.T) {
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_SEQPACKET|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	parentF := os.NewFile(uintptr(fds[0]), "sock-parent")
	childF := os.NewFile(uintptr(fds[1]), "sock-child")
	defer parentF.Close()
	defer childF.Close()
	memf, err := newSealedMemfd("test-shm", 4096)
	if err != nil {
		t.Fatal(err)
	}
	defer memf.Close()
	leakR, leakW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer leakR.Close()
	defer leakW.Close()
	devnull, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer devnull.Close()
	// Stage 1 marks every other descriptor close-on-exec before it execs
	// stage 2; this test starts stage 2 directly, so do the same here.
	// Otherwise a descriptor the test binary itself inherited without
	// close-on-exec (CI runners leak some) reaches stage 2 first and is
	// reported instead of fd 5.
	if err := markExtraFDsCloexecProc(3); err != nil {
		t.Fatal(err)
	}
	f := Flags{Role: "echo", Stage: 2, Mode: ModeLandlockOnly, Shm: 4096}
	argv := append([]string{"ombrine-echo", Marker}, f.Args()...)
	p, err := os.StartProcess("/proc/self/exe", argv, &os.ProcAttr{
		Dir:   "/",
		Env:   []string{},
		Files: []*os.File{devnull, devnull, devnull, childF, memf, leakW},
	})
	if err != nil {
		t.Fatal(err)
	}
	childF.Close()
	memf.Close()
	leakW.Close()
	buf := make([]byte, MaxReady)
	parentF.SetReadDeadline(time.Now().Add(10 * time.Second))
	n, err := parentF.Read(buf)
	if err != nil {
		p.Kill()
		p.Wait()
		t.Fatalf("read stage 2 reply: %v", err)
	}
	st, _ := p.Wait()
	r, err := decodeReady(buf[:n], nil)
	if err != nil {
		t.Fatalf("decode ready: %v", err)
	}
	if !strings.Contains(r.Err, "unexpected inherited descriptor 5") {
		t.Fatalf("stage 2 err = %q, want unexpected inherited descriptor 5", r.Err)
	}
	if st.ExitCode() != 5 {
		t.Fatalf("stage 2 exit = %v, want 5", st)
	}
}
