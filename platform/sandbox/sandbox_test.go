package sandbox

import (
	"encoding/binary"
	"errors"
	"net"
	"testing"
)

func TestCapsRoundTrip(t *testing.T) {
	for c := Cap(0); c <= allCaps; c++ {
		got, err := parseCaps(c.String())
		if err != nil || got != c {
			t.Errorf("%v: got %v, %v", c, got, err)
		}
	}
	for _, bad := range []string{"x", "fonts,fonts", "fonts,", ",", "FONTS", "gpu,x"} {
		if _, err := parseCaps(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, err := Available(0x80, Full); err == nil {
		t.Error("unknown capability accepted")
	}
}

func TestStreamConnBounds(t *testing.T) {
	a, b := net.Pipe()
	ca, cb := &streamConn{rw: a}, &streamConn{rw: b}
	defer ca.Close()
	defer cb.Close()
	go ca.WriteMsg([]byte("hello"))
	buf := make([]byte, 16)
	n, err := cb.ReadMsg(buf)
	if err != nil || string(buf[:n]) != "hello" {
		t.Fatal(n, err)
	}
	if err := ca.WriteMsg(make([]byte, MaxMsg+1)); !errors.Is(err, errMsgSize) {
		t.Fatal("oversized message written:", err)
	}
	// A length beyond the reader's buffer (or MaxMsg) is an error and
	// drops the connection: the peer is not trusted.
	go func() {
		var h [4]byte
		binary.LittleEndian.PutUint32(h[:], 1<<30)
		a.Write(h[:])
	}()
	if _, err := cb.ReadMsg(buf); !errors.Is(err, errMsgSize) {
		t.Fatal("huge length accepted:", err)
	}
	if _, err := cb.ReadMsg(buf); err == nil {
		t.Fatal("connection still open after a bad length")
	}
}
