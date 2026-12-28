// Package sandbox starts sandboxed helper processes from a description of
// what they need, hiding how each operating system confines them.
//
// A caller names a role and the capabilities its process needs (fonts, the
// GPU, video codecs); the backend for the running system turns them into
// its own rules on top of platform/helper: Landlock paths, device nodes
// and seccomp on Linux, Seatbelt rules on macOS, the token, desktop access
// and process mitigations on Windows. Roles are written once, without
// per-system code.
//
// What cannot be hidden is how strong the result is: Launch reports it
// (Process.Strength) and refuses to start below the level the caller
// requires, so a caller never silently gets a weaker sandbox. A capability
// the running system's backend cannot grant yet is an error, never
// dropped. On systems without helper processes (Android, iOS, the nogpu
// build tag) Launch returns ErrUnsupported and the caller stays in
// process.
package sandbox

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"browser/platform/helper"
)

// Cap is a set of capabilities: what a sandboxed process may use besides
// the base every helper gets (its executable's libraries, a few inert
// devices, its own /proc).
type Cap uint8

const (
	// ReadFonts: the system's and the user's font files and font
	// configuration, read-only. (On Linux the base already holds /usr,
	// so system fonts there are readable anyway; this adds the
	// directories outside it.)
	ReadFonts Cap = 1 << iota
	// GPU: the GPU driver (Linux: the render node, EGL and GLES;
	// Windows: desktop access for D3D11; macOS: Metal).
	GPU
	// VideoDecode and VideoEncode: the system's hardware or OS video
	// codecs (VA-API or V4L2, Media Foundation, VideoToolbox).
	VideoDecode
	VideoEncode

	allCaps = ReadFonts | GPU | VideoDecode | VideoEncode
)

var capNames = []struct {
	c    Cap
	name string
}{{ReadFonts, "fonts"}, {GPU, "gpu"}, {VideoDecode, "vdec"}, {VideoEncode, "venc"}}

func (c Cap) String() string {
	var parts []string
	for _, n := range capNames {
		if c&n.c != 0 {
			parts = append(parts, n.name)
		}
	}
	return strings.Join(parts, ",")
}

// parseCaps is the inverse of String (the child reads its capabilities
// from its argument vector).
func parseCaps(s string) (Cap, error) {
	var c Cap
	if s == "" {
		return 0, nil
	}
	for _, p := range strings.Split(s, ",") {
		found := false
		for _, n := range capNames {
			if p == n.name && c&n.c == 0 {
				c |= n.c
				found = true
			}
		}
		if !found {
			return 0, fmt.Errorf("sandbox: bad capability %q", p)
		}
	}
	return c, nil
}

// Level is how strongly a process is confined.
type Level int

const (
	// None: no sandbox (only reported, never launched).
	None Level = iota
	// Reduced: the system's weaker mode (Linux without user namespaces:
	// Landlock and seccomp only, host PIDs visible; Windows without an
	// AppContainer: the network stays reachable). Only on request.
	Reduced
	// Full: the system's complete sandbox.
	Full
)

func (l Level) String() string {
	switch l {
	case Full:
		return "full"
	case Reduced:
		return "reduced"
	}
	return "none"
}

// Strength is what a sandbox actually enforces.
type Strength struct {
	Level  Level
	Detail string // the backend's description, e.g. "userns+mountns+...+landlock6+nnp+nocaps+seccomp"
}

// Profile describes a process to launch.
type Profile struct {
	Caps    Cap
	Shm     int64 // shared memory size: page-aligned, at most helper.MaxShm; 0: one page
	Require Level // the weakest sandbox accepted; zero value: Full
	Stderr  *os.File
	// Test holds platform/helper's test-only flags (escape probes); nil
	// in production.
	Test *helper.TestOptions
	// TestReduced (tests only) uses the reduced sandbox even where the
	// full one is available, to test it.
	TestReduced bool
}

var (
	// ErrUnsupported: this system has no sandboxed helper processes.
	ErrUnsupported = helper.ErrUnsupported
	// ErrCapUnsupported: this system's backend cannot grant a capability.
	ErrCapUnsupported = errors.New("sandbox: capability not supported on this system")
	// ErrWeak: the sandbox available here is weaker than required.
	ErrWeak = errors.New("sandbox: only a weaker sandbox is available")
)

// MsgConn carries whole messages between the browser and a sandboxed
// process: SOCK_SEQPACKET on Linux, a stream with a 4-byte little-endian
// length before each message elsewhere. A message holds 1 to MaxMsg
// bytes (an empty packet reads as end of file on Linux, so empty
// messages are refused everywhere).
type MsgConn interface {
	WriteMsg(p []byte) error
	// ReadMsg reads one message into p and returns its length; a message
	// longer than p is an error.
	ReadMsg(p []byte) (int, error)
	Close() error
}

// MaxMsg bounds one message. A SOCK_SEQPACKET message must fit whole in
// the socket's send buffer (net.core.wmem_default, 208 KiB on most Linux
// systems).
const MaxMsg = 128 << 10

// Role is the code of a sandboxed process.
type Role struct {
	// Init runs before the sandbox is locked down (loading drivers and
	// system frameworks); nil for none.
	Init func(c *Child) error
	// Main runs after lockdown. It must call c.Ready once it can serve,
	// then serve until the connection closes.
	Main func(c *Child)
}

// Child is the sandboxed side of a role.
type Child struct {
	Caps Cap
	Conn MsgConn
	Shm  []byte
	s    *helper.Stage2
}

// Ready tells the browser that the process serves; payload (nil or a
// struct) travels as JSON in the ready message.
func (c *Child) Ready(payload any) error { return c.s.Ready(payload) }

// Fail reports a start-up error to the browser and exits.
func (c *Child) Fail(err error) { c.s.Fail(err) }

var (
	rolesMu sync.Mutex
	roles   = map[string]Role{}
)

// Register adds a role (from an init function, in every executable that
// may run it). It panics on a bad or duplicate registration.
func Register(name string, r Role) {
	if r.Main == nil {
		panic("sandbox: role without Main: " + name)
	}
	rolesMu.Lock()
	if _, dup := roles[name]; dup {
		rolesMu.Unlock()
		panic("sandbox: duplicate role " + name)
	}
	roles[name] = r
	rolesMu.Unlock()
	helper.Register(name, helper.RoleSpec{
		Policy: func(f *helper.Flags) (*helper.Policy, error) {
			caps, err := parseCaps(f.Arg)
			if err != nil {
				return nil, err
			}
			return policyFor(caps)
		},
		Main: func(s *helper.Stage2) { runChild(r, s) },
	})
}

func runChild(r Role, s *helper.Stage2) {
	caps, err := parseCaps(s.Flags.Arg)
	if err != nil {
		s.Fail(err)
	}
	conn, err := childConn(s)
	if err != nil {
		s.Fail(err)
	}
	defer conn.Close()
	c := &Child{Caps: caps, Conn: conn, Shm: s.Shm, s: s}
	if r.Init != nil {
		if err := r.Init(c); err != nil {
			s.Fail(err)
		}
	}
	if err := s.LockDown(lockSteps(caps)...); err != nil {
		s.Fail(err)
	}
	r.Main(c)
}

// RunIfChild runs the role this process was started for and never
// returns, or returns at once in the browser. Call it first in main.
func RunIfChild() { helper.RunIfHelper() }

// IsChild reports whether this process was started as a sandboxed role.
func IsChild() bool { return helper.IsInvocation() }

// readyTimeout bounds the wait for a role's Ready message.
const readyTimeout = 10 * time.Second

// Process is a running sandboxed process.
type Process struct {
	Pid  int
	Conn MsgConn
	Shm  []byte // shared with the process, which may change it at any time

	strength Strength
	h        *helper.Process
}

// Strength reports what confines the process.
func (p *Process) Strength() Strength { return p.strength }

// Kill ends the process (Done closes once it is reaped).
func (p *Process) Kill() { p.h.Kill() }

// Done is closed when the process has exited and been reaped.
func (p *Process) Done() <-chan struct{} { return p.h.Done() }

// ExitState is the process's exit status once Done is closed.
func (p *Process) ExitState() *os.ProcessState { return p.h.ExitState() }

// Close kills the process, waits for it, and releases the connection and
// the shared memory. Shm must no longer be used.
func (p *Process) Close() {
	p.h.Kill()
	<-p.h.Done()
	p.Conn.Close()
	p.h.Unmap()
}

// Available reports the sandbox Launch would use for caps and require,
// or why there is none.
func Available(caps Cap, require Level) (Strength, error) {
	if require == None {
		require = Full
	}
	if caps&^allCaps != 0 {
		return Strength{}, fmt.Errorf("sandbox: unknown capabilities %#x", uint8(caps&^allCaps))
	}
	if err := supported(caps); err != nil {
		return Strength{}, err
	}
	if _, why := helper.Available(false); why == "" {
		return Strength{Level: Full}, nil
	} else if require == Full {
		return Strength{}, fmt.Errorf("%w: %s", ErrWeak, why)
	}
	if reducedMode < 0 {
		return Strength{}, ErrWeak
	}
	if _, why := helper.Available(true); why != "" {
		return Strength{}, fmt.Errorf("sandbox: unavailable: %s", why)
	}
	return Strength{Level: Reduced}, nil
}

// Launch starts role in a sandbox granting p.Caps and waits for its Ready
// message. payload, if not nil, receives the role's ready payload.
func Launch(role string, p Profile, payload any) (*Process, error) {
	st, err := Available(p.Caps, p.Require)
	if err != nil {
		return nil, err
	}
	if p.TestReduced {
		// Only with an explicit Reduced: the zero Require means Full.
		if p.Require != Reduced || reducedMode < 0 {
			return nil, ErrWeak
		}
		st.Level = Reduced
	}
	if p.Shm == 0 {
		p.Shm = 4096
	}
	if p.Shm < 0 || p.Shm > helper.MaxShm || p.Shm%4096 != 0 {
		return nil, errors.New("sandbox: bad shared memory size")
	}
	mode := helper.ModeFull
	if st.Level == Reduced {
		mode = helper.Mode(reducedMode)
	}
	o := helper.SpawnOptions{Role: role, Mode: mode, ShmSize: p.Shm, Arg: p.Caps.String(), Test: p.Test, Stderr: p.Stderr}
	h, err := spawn(o, p.Caps)
	if err != nil {
		return nil, fmt.Errorf("sandbox: start %s: %w", role, err)
	}
	ready, err := h.WaitReady(readyTimeout, payload)
	if err != nil {
		h.Kill()
		<-h.Done()
		closeHelper(h)
		h.Unmap()
		return nil, fmt.Errorf("sandbox: %s: %w", role, err)
	}
	st.Detail = ready.Sandbox
	return &Process{Pid: h.Pid, Conn: parentConn(h), Shm: h.Shm, strength: st, h: h}, nil
}

// Stage2 exposes the platform/helper stage under the role, for
// system-specific tests (escape probes); roles must not need it.
func (c *Child) Stage2() *helper.Stage2 { return c.s }
