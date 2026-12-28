package wire

import (
	"encoding/binary"
	"io"
	"net"
	"sync"
)

type Conn interface {
	Send(Msg) error
	Recv() (Msg, error)
	Close() error
}
type transport struct {
	rw     io.ReadWriteCloser
	packet *net.UnixConn
	mu     sync.Mutex
}

func NewPacketConn(c *net.UnixConn) Conn      { return &transport{rw: c, packet: c} }
func NewStreamConn(c io.ReadWriteCloser) Conn { return &transport{rw: c} }
func (t *transport) Close() error             { return t.rw.Close() }
func (t *transport) Send(m Msg) error {
	b, e := Encode(nil, m)
	if e != nil {
		return e
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.packet != nil {
		n, e := t.packet.Write(b)
		if e == nil && n != len(b) {
			e = io.ErrShortWrite
		}
		return e
	}
	b = append(binary.LittleEndian.AppendUint32(nil, uint32(len(b))), b...)
	for len(b) > 0 {
		n, e := t.rw.Write(b)
		if e != nil {
			return e
		}
		if n <= 0 {
			return io.ErrShortWrite
		}
		b = b[n:]
	}
	return nil
}
func (t *transport) Recv() (Msg, error) {
	b := make([]byte, MaxMsg+1)
	if t.packet != nil {
		n, _, _, _, e := t.packet.ReadMsgUnix(b, nil)
		if e != nil {
			return Msg{}, e
		}
		if n > MaxMsg {
			t.Close()
			return Msg{}, ErrProtocol
		}
		m, e := Decode(b[:n])
		if e != nil {
			t.Close()
		}
		return m, e
	}
	var h [4]byte
	if _, e := io.ReadFull(t.rw, h[:]); e != nil {
		return Msg{}, e
	}
	n := binary.LittleEndian.Uint32(h[:])
	if n < 12 || n > MaxMsg {
		t.Close()
		return Msg{}, ErrProtocol
	}
	_, e := io.ReadFull(t.rw, b[:n])
	if e != nil {
		return Msg{}, e
	}
	m, e := Decode(b[:n])
	if e != nil {
		t.Close()
	}
	return m, e
}

// MsgConn is a connection that keeps message boundaries (as
// platform/sandbox.MsgConn; declared here so wire does not depend on it).
type MsgConn interface {
	WriteMsg(p []byte) error
	ReadMsg(p []byte) (int, error)
	Close() error
}

type msgTransport struct {
	c  MsgConn
	mu sync.Mutex
}

// NewMsgConn carries one wire message per MsgConn message.
func NewMsgConn(c MsgConn) Conn { return &msgTransport{c: c} }

func (t *msgTransport) Close() error { return t.c.Close() }

func (t *msgTransport) Send(m Msg) error {
	b, e := Encode(nil, m)
	if e != nil {
		return e
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.c.WriteMsg(b)
}

func (t *msgTransport) Recv() (Msg, error) {
	b := make([]byte, MaxMsg)
	n, e := t.c.ReadMsg(b)
	if e != nil {
		return Msg{}, e
	}
	m, e := Decode(b[:n])
	if e != nil {
		t.c.Close()
	}
	return m, e
}
