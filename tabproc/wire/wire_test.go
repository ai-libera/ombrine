package wire

import (
	"bytes"
	"context"
	"io"
	"net"
	"testing"
	"time"
)

func FuzzDecode(f *testing.F) { f.Add([]byte{}); f.Fuzz(func(t *testing.T, b []byte) { Decode(b) }) }
func FuzzReader(f *testing.F) {
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, b []byte) {
		r := NewReader(b)
		r.U8()
		r.U16()
		r.U32()
		r.U64()
		r.Bool()
		r.Str(64)
		r.Bytes(128)
		r.Count(10)
		r.Done()
	})
}
func TestMux(t *testing.T) {
	a, b := net.Pipe()
	x := NewMux(NewStreamConn(a), nil, MuxOptions{})
	y := NewMux(NewStreamConn(b), func(m Msg, r Responder) {
		if m.Kind == 1 {
			r.Reply(1, m.Payload)
			return
		}
		s := r.Stream()
		s.Write(bytes.Repeat([]byte{7}, 200000))
		s.Close(nil)
	}, MuxOptions{})
	defer x.Close()
	defer y.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	v, e := x.Call(ctx, 1, []byte("hello"))
	if e != nil || string(v.Payload) != "hello" {
		t.Fatal(v, e)
	}
	_, s, e := x.CallStream(ctx, 2, nil)
	if e != nil {
		t.Fatal(e)
	}
	p, e := io.ReadAll(s)
	if e != nil || len(p) != 200000 {
		t.Fatal(len(p), e)
	}
}
func TestCodec(t *testing.T) {
	var w Writer
	w.Str("abc")
	w.Bool(true)
	w.U64(123)
	r := NewReader(w.Out())
	if r.Str(4) != "abc" || !r.Bool() || r.U64() != 123 || r.Done() != nil {
		t.Fatal("codec")
	}
	if _, e := Decode(make([]byte, MaxMsg+1)); e == nil {
		t.Fatal("size")
	}
}
func TestCancellation(t *testing.T) {
	a, b := net.Pipe()
	seen := make(chan struct{})
	x := NewMux(NewStreamConn(a), nil, MuxOptions{})
	y := NewMux(NewStreamConn(b), func(m Msg, r Responder) { <-r.Canceled(); close(seen) }, MuxOptions{})
	defer x.Close()
	defer y.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, e := x.Call(ctx, 1, nil); e == nil {
		t.Fatal("cancel")
	}
	select {
	case <-seen:
	case <-time.After(time.Second):
		t.Fatal("handler not canceled")
	}
}
func TestQueueOverflow(t *testing.T) {
	a, b := net.Pipe()
	block := make(chan struct{})
	defer close(block)
	x := NewMux(NewStreamConn(a), nil, MuxOptions{})
	y := NewMux(NewStreamConn(b), func(Msg, Responder) { <-block }, MuxOptions{Workers: 1, Queue: 1})
	defer x.Close()
	defer y.Close()
	for i := 0; i < 10; i++ {
		if x.Notify(1, nil) != nil {
			break
		}
	}
	select {
	case <-y.Done():
	case <-time.After(time.Second):
		t.Fatal("queue grew")
	}
}
func TestUnknownReply(t *testing.T) {
	a, b := net.Pipe()
	m := NewMux(NewStreamConn(a), nil, MuxOptions{})
	defer m.Close()
	c := NewStreamConn(b)
	defer c.Close()
	c.Send(Msg{ID: 99, Flags: FlagReply})
	select {
	case <-m.Done():
	case <-time.After(time.Second):
		t.Fatal("unknown reply accepted")
	}
}
func TestCreditWindow(t *testing.T) {
	a, b := net.Pipe()
	finished := make(chan struct{})
	x := NewMux(NewStreamConn(a), nil, MuxOptions{Window: 1024})
	y := NewMux(NewStreamConn(b), func(m Msg, r Responder) { s := r.Stream(); s.Write(make([]byte, 2048)); close(finished); s.Close(nil) }, MuxOptions{Window: 1024})
	defer x.Close()
	defer y.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, s, e := x.CallStream(ctx, 1, nil)
	if e != nil {
		t.Fatal(e)
	}
	select {
	case <-finished:
		t.Fatal("exceeded window")
	case <-time.After(20 * time.Millisecond):
	}
	p, e := io.ReadAll(s)
	if e != nil || len(p) != 2048 {
		t.Fatal(len(p), e)
	}
}
func TestBadControls(t *testing.T) {
	for _, v := range []Msg{{ID: 1, Flags: flagCredit, Payload: []byte{0, 0, 0, 0}}, {ID: 1, Flags: FlagMore}, {ID: 1, Flags: FlagReply | FlagMore}, {ID: 1, Flags: FlagError}} {
		a, b := net.Pipe()
		m := NewMux(NewStreamConn(a), nil, MuxOptions{})
		c := NewStreamConn(b)
		if e := c.Send(v); e != nil {
			t.Fatal(e)
		}
		select {
		case <-m.Done():
		case <-time.After(time.Second):
			t.Fatal("accepted", v)
		}
		m.Close()
		c.Close()
	}
}
func TestCancellationBlockedPeer(t *testing.T) {
	a, b := net.Pipe()
	m := NewMux(NewStreamConn(a), nil, MuxOptions{})
	defer m.Close()
	defer b.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, e := m.Call(ctx, 1, nil); e != context.DeadlineExceeded {
		t.Fatal(e)
	}
}
