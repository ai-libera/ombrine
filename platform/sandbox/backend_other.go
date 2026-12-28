//go:build (!linux && !windows && !darwin) || android || ios || nogpu

package sandbox

import "browser/platform/helper"

// No sandboxed helper processes here (Android: tab processes come later
// through the Java shell; iOS: none): Launch returns ErrUnsupported.
const reducedMode = -1

func supported(caps Cap) error                    { return ErrUnsupported }
func policyFor(caps Cap) (*helper.Policy, error)  { return nil, ErrUnsupported }
func lockSteps(caps Cap) []string                 { return nil }
func closeHelper(h *helper.Process)               {}
func parentConn(h *helper.Process) MsgConn        { return nil }
func childConn(s *helper.Stage2) (MsgConn, error) { return nil, ErrUnsupported }
func spawn(o helper.SpawnOptions, caps Cap) (*helper.Process, error) {
	return nil, ErrUnsupported
}
