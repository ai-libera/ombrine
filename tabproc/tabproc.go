// Package tabproc runs tab processes: sandboxed copies of the browser that
// each host one tab's engine (docs/tab-isolation.md). The sandbox itself
// comes from platform/sandbox, so this package has no per-system code.
package tabproc

import (
	"errors"
	"os"
	"sync"

	"browser/platform/helper"
	"browser/platform/sandbox"
)

// Role is the sandbox role of tab processes.
const Role = "tab"

// ErrUnsupported: no tab processes on this system (the tab stays in the
// browser process).
var ErrUnsupported = sandbox.ErrUnsupported

// DefaultShm is the frame memory of a tab process: shared memory costs
// nothing until written, and this holds two frames of a large window.
const DefaultShm = 256 << 20

// SpawnOptions describe a tab process.
type SpawnOptions struct {
	ShmSize int64         // page-aligned; 0: DefaultShm
	Caps    sandbox.Cap   // beyond fonts: GPU, video for sites allowed them
	Require sandbox.Level // zero value: the full sandbox
	Stderr  *os.File
	Test    *helper.TestOptions // tests only
	// TestReduced (tests only): the reduced sandbox even where the full
	// one is available.
	TestReduced bool
}

// Proc is a running tab process. Close releases it (Shm becomes invalid).
type Proc struct{ *sandbox.Process }

// Spawn starts a tab process and waits for it to be ready.
func Spawn(o SpawnOptions) (*Proc, error) {
	if o.ShmSize == 0 {
		o.ShmSize = DefaultShm
	}
	p, err := sandbox.Launch(Role, sandbox.Profile{
		Caps: sandbox.ReadFonts | o.Caps, Shm: o.ShmSize, Require: o.Require,
		Stderr: o.Stderr, Test: o.Test, TestReduced: o.TestReduced,
	}, nil)
	if err != nil {
		return nil, err
	}
	return &Proc{p}, nil
}

var (
	mainMu sync.RWMutex
	mainFn func(*sandbox.Child)
)

// SetMain installs the tab process's main, in every executable that may
// run the role, before sandbox.RunIfChild. It runs locked down and must
// call c.Ready once it serves.
func SetMain(fn func(c *sandbox.Child)) {
	mainMu.Lock()
	mainFn = fn
	mainMu.Unlock()
}

func init() { sandbox.Register(Role, sandbox.Role{Main: serve}) }

func serve(c *sandbox.Child) {
	mainMu.RLock()
	fn := mainFn
	mainMu.RUnlock()
	if fn == nil {
		c.Fail(errors.New("tab: no main installed"))
	}
	fn(c)
}
