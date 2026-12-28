//go:build linux

package wire

import (
	"net"
	"os"
	"syscall"
	"testing"
)

func TestPacket(t *testing.T) {
	fds, e := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_SEQPACKET, 0)
	if e != nil {
		t.Fatal(e)
	}
	ends := make([]Conn, 2)
	for i, fd := range fds {
		f := os.NewFile(uintptr(fd), "socket")
		c, e := net.FileConn(f)
		f.Close()
		if e != nil {
			t.Fatal(e)
		}
		ends[i] = NewPacketConn(c.(*net.UnixConn))
		defer ends[i].Close()
	}
	if e := ends[0].Send(Msg{Kind: 42, Payload: []byte("packet")}); e != nil {
		t.Fatal(e)
	}
	m, e := ends[1].Recv()
	if e != nil || m.Kind != 42 || string(m.Payload) != "packet" {
		t.Fatal(m, e)
	}
}

// A full-size message fits a SOCK_SEQPACKET socket with the default
// buffer sizes (MaxMsg is below net.core.wmem_default).
func TestPacketMaxMsg(t *testing.T) {
	fds, e := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_SEQPACKET, 0)
	if e != nil {
		t.Fatal(e)
	}
	ends := make([]Conn, 2)
	for i, fd := range fds {
		f := os.NewFile(uintptr(fd), "socket")
		c, e := net.FileConn(f)
		f.Close()
		if e != nil {
			t.Fatal(e)
		}
		ends[i] = NewPacketConn(c.(*net.UnixConn))
		defer ends[i].Close()
	}
	go ends[0].Send(Msg{Kind: 1, Payload: make([]byte, MaxMsg-12)})
	m, e := ends[1].Recv()
	if e != nil || len(m.Payload) != MaxMsg-12 {
		t.Fatalf("full-size message: %d bytes, %v", len(m.Payload), e)
	}
}
