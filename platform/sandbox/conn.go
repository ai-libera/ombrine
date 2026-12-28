package sandbox

import (
	"encoding/binary"
	"errors"
	"io"
	"sync"
)

var errMsgSize = errors.New("sandbox: message too long")

// streamConn frames messages on a stream with a 4-byte little-endian
// length (the framing platform/helper uses on macOS and Windows).
type streamConn struct {
	rw  io.ReadWriteCloser
	wmu sync.Mutex
	rmu sync.Mutex
}

func (c *streamConn) WriteMsg(p []byte) error {
	if len(p) == 0 || len(p) > MaxMsg {
		return errMsgSize
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	var h [4]byte
	binary.LittleEndian.PutUint32(h[:], uint32(len(p)))
	if _, err := c.rw.Write(h[:]); err != nil {
		return err
	}
	_, err := c.rw.Write(p)
	return err
}

func (c *streamConn) ReadMsg(p []byte) (int, error) {
	c.rmu.Lock()
	defer c.rmu.Unlock()
	var h [4]byte
	if _, err := io.ReadFull(c.rw, h[:]); err != nil {
		return 0, err
	}
	n := binary.LittleEndian.Uint32(h[:])
	if n == 0 || n > MaxMsg || int(n) > len(p) {
		// The peer is not trusted: drop the connection rather than read
		// an unbounded or unexpected body.
		c.rw.Close()
		return 0, errMsgSize
	}
	if _, err := io.ReadFull(c.rw, p[:n]); err != nil {
		return 0, err
	}
	return int(n), nil
}

func (c *streamConn) Close() error { return c.rw.Close() }
