package webapi

import (
	"io"
	"net"
	"testing"
	"time"

	"browser/netload"
)

type wsObservedConn struct {
	net.Conn
	started chan struct{}
}

func (c *wsObservedConn) Write(p []byte) (int, error) {
	select {
	case c.started <- struct{}{}:
	default:
	}
	return c.Conn.Write(p)
}

func startWSBudgetWriter(t *testing.T, c *wsConn) (net.Conn, <-chan struct{}, <-chan struct{}) {
	t.Helper()
	local, peer := net.Pipe()
	peer.SetDeadline(time.Now().Add(5 * time.Second))
	conn := &wsObservedConn{local, make(chan struct{}, 1)}
	c.conn = conn
	done := make(chan struct{})
	go func() {
		defer close(done)
		// Successful writes in these tests have no bufferedAmount delta.
		(*Window)(nil).wsWriter(nil, c, conn, netload.WebSocketDeflate{})
	}()
	t.Cleanup(func() {
		peer.Close()
		c.abort()
		waitWSWriter(t, done)
	})
	return peer, conn.started, done
}

func waitWSWriter(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("writer timed out")
	}
}

func TestWSBlockedWriterBudget(t *testing.T) {
	for _, size := range []int{0, 1} {
		nb := newNetBudget()
		c := newWSConn(nb, func() {})
		f := wsFrame{op: 2, payload: make([]byte, size)}
		for i := 0; i < wsMaxSendFrames; i++ {
			if !c.enqueue(f) {
				t.Fatalf("frame %d refused", i)
			}
		}
		peer, started, done := startWSBudgetWriter(t, c)
		waitWSWriter(t, started)
		if c.enqueue(f) {
			t.Fatal("blocked write lost its slot")
		}
		held, _, _, _ := nb.usage()
		if held != int64(wsMaxSendFrames*(wsFrameCharge+size)) {
			t.Fatalf("held %d", held)
		}
		for i := 0; i < 100; i++ {
			c.enqueuePong([]byte{byte(i)})
		}
		if !c.enqueue(wsFrame{op: 8, payload: []byte{3, 232}}) {
			t.Fatal("close refused")
		}
		if size == 0 {
			c.abort()
		} else {
			peer.Close()
		}
		waitWSWriter(t, done)
		if nb.held != 0 || c.head != nil || c.tail != nil || c.pong != nil || c.outstanding != 0 {
			t.Fatal("writer cleanup incomplete")
		}
	}
}

func TestWSCloseAtFullBudget(t *testing.T) {
	nb := newNetBudget()
	nb.limit = wsFrameCharge
	c := newWSConn(nb, func() {})
	if !c.enqueue(wsFrame{op: 1}) || c.enqueue(wsFrame{op: 2}) {
		t.Fatal("data admission")
	}
	c.enqueuePong([]byte{1})
	c.enqueuePong([]byte{2})
	defer wsSendLimit.Store(wsSendLimit.Swap(0))
	if !c.enqueue(wsFrame{op: 8, payload: []byte{3, 232}}) || c.enqueue(wsFrame{op: 8}) {
		t.Fatal("close admission")
	}
	peer, _, done := startWSBudgetWriter(t, c)
	var wire [21]byte
	if _, err := io.ReadFull(peer, wire[:]); err != nil {
		t.Fatal(err)
	}
	if wire[0] != 0x81 || wire[6] != 0x8a || wire[12]^wire[8] != 2 || wire[13] != 0x88 {
		t.Fatalf("unexpected frames %x", wire)
	}
	if held, _, _, _ := nb.usage(); held != 0 {
		t.Fatalf("held after successful write: %d", held)
	}
	c.abort()
	waitWSWriter(t, done)
}
