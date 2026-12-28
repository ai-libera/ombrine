//go:build linux && !android && !nogpu

package sandbox

import (
	"errors"
	"fmt"
	"net"
	"os"

	gpusandbox "browser/platform/gpu/sandbox"
	"browser/platform/helper"
)

// reducedMode is the helper mode behind Reduced.
const reducedMode = int(helper.ModeLandlockOnly)

func supported(caps Cap) error {
	if caps&(VideoDecode|VideoEncode) != 0 {
		return fmt.Errorf("%w: %v", ErrCapUnsupported, caps&(VideoDecode|VideoEncode))
	}
	return nil
}

// policyFor runs in the child's stage 1, on the host's view: fonts become
// read-only directory rules; the GPU becomes the detected device nodes,
// sysfs directories, driver configuration and the extra syscalls the
// drivers need (platform/gpu/sandbox, shared with the GPU helper).
func policyFor(caps Cap) (*helper.Policy, error) {
	if err := supported(caps); err != nil {
		return nil, err
	}
	p := &helper.Policy{Env: []string{"TZ=UTC", "LANG=C.UTF-8"}}
	if caps&ReadFonts != 0 {
		p.ReadOnly = append(p.ReadOnly, fontDirs("/etc/fonts")...)
	}
	if caps&GPU != 0 {
		d, err := gpusandbox.Detect("")
		if err != nil {
			return nil, fmt.Errorf("sandbox: detect GPU: %w", err)
		}
		g := gpusandbox.Policy(d)
		p.DevNodes = append(p.DevNodes, g.DevNodes...)
		p.ReadOnly = append(p.ReadOnly, g.ReadOnly...)
		p.ListDirs = append(p.ListDirs, g.ListDirs...)
		p.SysDirs = append(p.SysDirs, g.SysDirs...)
		p.Env = append(p.Env, g.Env...)
		p.Seccomp = append(p.Seccomp, g.Seccomp...)
	}
	return p, nil
}

// lockSteps: everything is in the policy on Linux.
func lockSteps(caps Cap) []string { return nil }

func spawn(o helper.SpawnOptions, caps Cap) (*helper.Process, error) { return helper.Spawn(o) }

func closeHelper(h *helper.Process) { h.Conn.Close() }

func parentConn(h *helper.Process) MsgConn { return packetConn{c: h.Conn} }

func childConn(s *helper.Stage2) (MsgConn, error) {
	// net.FileConn works on a duplicate; the original descriptor must
	// stay open (platform/helper writes the ready message to it), so its
	// *os.File lives as long as the connection: dropped, its finalizer
	// would close the descriptor at the next GC.
	f := os.NewFile(uintptr(s.Sock), "sandbox-socket")
	c, err := net.FileConn(f)
	if err != nil {
		return nil, err
	}
	u, ok := c.(*net.UnixConn)
	if !ok {
		c.Close()
		return nil, errors.New("sandbox: socket is not a unix socket")
	}
	return packetConn{c: u, orig: f}, nil
}

// packetConn: SOCK_SEQPACKET keeps message boundaries.
type packetConn struct {
	c    *net.UnixConn
	orig *os.File // the child's inherited descriptor (nil in the parent)
}

func (c packetConn) WriteMsg(p []byte) error {
	if len(p) == 0 || len(p) > MaxMsg {
		return errMsgSize
	}
	_, err := c.c.Write(p)
	return err
}

func (c packetConn) ReadMsg(p []byte) (int, error) {
	if len(p) > MaxMsg {
		p = p[:MaxMsg]
	}
	n, _, flags, _, err := c.c.ReadMsgUnix(p, nil)
	if err != nil {
		return 0, err
	}
	if flags&msgTrunc != 0 {
		// A packet longer than p: the peer is not trusted, so this is
		// an error that ends the connection, never a shorter message.
		c.Close()
		return 0, errMsgSize
	}
	return n, nil
}

// Close closes this side's descriptor. In the child the inherited one
// stays open (Ready and Fail write to it), so the browser sees the end
// of the connection only when the process exits: a role ends by
// returning from Main, not by closing Conn.
func (c packetConn) Close() error { return c.c.Close() }

const msgTrunc = 0x20 // MSG_TRUNC
