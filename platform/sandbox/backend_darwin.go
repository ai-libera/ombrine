//go:build darwin && !ios && !nogpu

package sandbox

import (
	"fmt"

	"browser/gfx/text"
	"browser/platform/helper"
)

// reducedMode: macOS has one mode (the Seatbelt profile).
const reducedMode = -1

func supported(caps Cap) error {
	if bad := caps & (GPU | VideoDecode | VideoEncode); bad != 0 {
		return fmt.Errorf("%w: %v", ErrCapUnsupported, bad)
	}
	return nil
}

// policyFor: the Seatbelt profile allows reading the policy's ReadOnly
// paths and nothing else beyond helper.BaseProfile.
func policyFor(caps Cap) (*helper.Policy, error) {
	if err := supported(caps); err != nil {
		return nil, err
	}
	p := &helper.Policy{Env: []string{"TZ=UTC", "LANG=C.UTF-8"}}
	if caps&ReadFonts != 0 {
		p.ReadOnly = append(p.ReadOnly, text.DefaultFontDirs()...)
	}
	return p, nil
}

func lockSteps(caps Cap) []string { return nil }

func spawn(o helper.SpawnOptions, caps Cap) (*helper.Process, error) { return helper.Spawn(o) }

func closeHelper(h *helper.Process) { h.Conn.Close() }

func parentConn(h *helper.Process) MsgConn { return &streamConn{rw: h.Conn} }

func childConn(s *helper.Stage2) (MsgConn, error) { return &streamConn{rw: s.Conn}, nil }
