//go:build linux && !android && !nogpu

package tabproc

import (
	"errors"
	"fmt"
	"net"
	"os"
	"time"

	"browser/gfx/text"
	"browser/platform/helper"
)

func init() { helper.Register(Role, helper.RoleSpec{Policy: policy, Main: serve}) }

func policy(f *helper.Flags) (*helper.Policy, error) {
	if f.Arg != "" {
		return nil, errors.New("tab: unexpected role argument")
	}
	p := &helper.Policy{Env: []string{"TZ=UTC", "LANG=C.UTF-8"}}
	for _, path := range append(text.DefaultFontDirs(), "/etc/fonts") {
		if st, err := os.Stat(path); err == nil && st.IsDir() {
			p.ReadOnly = append(p.ReadOnly, path)
		}
	}
	return p, nil
}

func serve(s *helper.Stage2) {
	mainMu.RLock()
	fn := mainFn
	mainMu.RUnlock()
	if fn == nil {
		s.Fail(errors.New("tab: no main installed"))
	}
	f := os.NewFile(uintptr(s.Sock), "tab-socket")
	c, err := net.FileConn(f)
	defer f.Close()
	if err != nil {
		s.Fail(err)
	}
	conn, ok := c.(*net.UnixConn)
	if !ok {
		c.Close()
		s.Fail(errors.New("tab: invalid socket"))
	}
	defer conn.Close()
	if err := s.LockDown(); err != nil {
		s.Fail(err)
	}
	fn(s, conn, s.Shm)
}

// Spawn waits at most ten seconds for the child's Ready message.
func Spawn(o SpawnOptions) (*Proc, error) {
	if o.Mode != helper.ModeFull && o.Mode != helper.ModeLandlockOnly {
		return nil, errors.New("tab: invalid sandbox mode")
	}
	if o.ShmSize == 0 {
		o.ShmSize = 256 << 20
	}
	if o.ShmSize < 0 || o.ShmSize > helper.MaxShm || o.ShmSize%4096 != 0 {
		return nil, errors.New("tab: invalid shared memory size")
	}
	if _, why := helper.Available(o.Mode == helper.ModeLandlockOnly); why != "" {
		return nil, fmt.Errorf("tab sandbox unavailable: %s", why)
	}
	p, err := helper.Spawn(helper.SpawnOptions{Role: Role, Mode: o.Mode, ShmSize: o.ShmSize, Stderr: o.Stderr, Test: o.Test})
	if err != nil {
		return nil, fmt.Errorf("tab: start sandbox: %w", err)
	}
	proc := &Proc{Pid: p.Pid, Conn: p.Conn, Shm: p.Shm, process: p}
	if _, err := p.WaitReady(10*time.Second, nil); err != nil {
		proc.Close()
		return nil, err
	}
	return proc, nil
}
