// Package tabproc starts confined tab processes using platform/helper.
package tabproc

import (
	"net"
	"os"
	"sync"

	"browser/platform/helper"
)

const Role = "tab"

var ErrUnsupported = helper.ErrUnsupported

type SpawnOptions struct {
	ShmSize int64
	Mode    helper.Mode
	Stderr  *os.File
	Test    *helper.TestOptions
}

// Proc owns a child, its socket and its shared mapping. Close releases all three.
type Proc struct {
	Pid     int
	Conn    *net.UnixConn
	Shm     []byte
	process *helper.Process
}

func (p *Proc) Kill()                       { p.process.Kill() }
func (p *Proc) Done() <-chan struct{}       { return p.process.Done() }
func (p *Proc) ExitState() *os.ProcessState { return p.process.ExitState() }

// Close invalidates Shm; callers must stop using all views before calling it.
func (p *Proc) Close() {
	p.Kill()
	<-p.Done()
	p.Conn.Close()
	p.process.Unmap()
}

var mainMu sync.RWMutex
var mainFn func(*helper.Stage2, *net.UnixConn, []byte)

// SetMain installs the entry point before RunIfHelper dispatches the role.
// The entry point receives a locked-down stage and must send Ready when prepared.
func SetMain(fn func(*helper.Stage2, *net.UnixConn, []byte)) {
	mainMu.Lock()
	mainFn = fn
	mainMu.Unlock()
}
