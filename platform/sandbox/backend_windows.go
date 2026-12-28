//go:build windows && !nogpu

package sandbox

import (
	"fmt"

	"browser/platform/helper"
)

// reducedMode is the helper mode behind Reduced (no AppContainer: the
// network stays reachable).
const reducedMode = int(helper.ModeLandlockOnly)

func supported(caps Cap) error {
	if bad := caps & (VideoDecode | VideoEncode); bad != 0 {
		return fmt.Errorf("%w: %v", ErrCapUnsupported, bad)
	}
	return nil
}

// policyFor: the token and the job are fixed on Windows; the system font
// directory is readable from an AppContainer.
func policyFor(caps Cap) (*helper.Policy, error) {
	if err := supported(caps); err != nil {
		return nil, err
	}
	return &helper.Policy{}, nil
}

// lockSteps: without the GPU a process needs no win32k system calls (no
// USER, GDI or D3D); a pure-Go process makes no dynamic code.
func lockSteps(caps Cap) []string {
	steps := []string{helper.LockNoDynCode, helper.LockStrictHandle}
	if caps&GPU == 0 {
		steps = append(steps, helper.LockWin32k+"?")
	}
	return steps
}

func spawn(o helper.SpawnOptions, caps Cap) (*helper.Process, error) {
	o.Desktop = caps&GPU != 0 // D3D11 needs the desktop
	return helper.Spawn(o)
}

func closeHelper(h *helper.Process) { h.Conn.Close() }

func parentConn(h *helper.Process) MsgConn { return &streamConn{rw: h.Conn} }

func childConn(s *helper.Stage2) (MsgConn, error) { return &streamConn{rw: s.Conn}, nil }
