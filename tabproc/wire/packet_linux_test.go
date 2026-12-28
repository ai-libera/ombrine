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
