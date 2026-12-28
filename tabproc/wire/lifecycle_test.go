package wire

import (
	"context"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

// A peer that stops reading must not block Notify (the caller may be the
// ui goroutine): notifications queue, and a full queue fails the
// connection.
func TestNotifyNonReadingPeer(t *testing.T) {
	a, b := net.Pipe()
	defer b.Close()
	m := NewMux(NewStreamConn(a), nil, MuxOptions{})
	defer m.Close()
	done := make(chan error, 1)
	go func() {
		p := make([]byte, 60<<10)
		var err error
		for i := 0; i < 1000 && err == nil; i++ {
			err = m.Notify(1, p)
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("60 MB of notifications queued for a peer that never reads")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Notify blocked on a peer that never reads")
	}
	select {
	case <-m.Done():
	case <-time.After(time.Second):
		t.Fatal("connection not failed when the queue filled")
	}
}

// Close cancels every handler, notifications included.
func TestCloseCancelsNotificationHandlers(t *testing.T) {
	a, b := net.Pipe()
	got := make(chan Responder, 1)
	m := NewMux(NewStreamConn(a), func(_ Msg, r Responder) {
		got <- r
		<-r.Canceled()
	}, MuxOptions{})
	peer := NewStreamConn(b)
	defer peer.Close()
	if err := peer.Send(Msg{Kind: 3}); err != nil {
		t.Fatal(err)
	}
	r := <-got
	m.Close()
	select {
	case <-r.Canceled():
	case <-time.After(2 * time.Second):
		t.Fatal("notification handler not canceled by Close")
	}
}

// After a cancel, the Mux answers the caller itself; the old handler's
// late reply is dropped, and a reused request ID fails the connection.
func TestCanceledRequestRetired(t *testing.T) {
	a, b := net.Pipe()
	got := make(chan Responder, 1)
	m := NewMux(NewStreamConn(a), func(_ Msg, r Responder) { got <- r }, MuxOptions{})
	defer m.Close()
	peer := NewStreamConn(b)
	defer peer.Close()
	msgs := make(chan Msg, 8)
	go func() {
		for {
			v, err := peer.Recv()
			if err != nil {
				close(msgs)
				return
			}
			v.Payload = append([]byte(nil), v.Payload...)
			msgs <- v
		}
	}()
	if err := peer.Send(Msg{Kind: 5, ID: 7}); err != nil {
		t.Fatal(err)
	}
	old := <-got
	if err := peer.Send(Msg{Flags: FlagCancel, ID: 7}); err != nil {
		t.Fatal(err)
	}
	select {
	case v := <-msgs:
		if v.ID != 7 || v.Flags != FlagReply|FlagError {
			t.Fatalf("answer to cancel: %+v", v)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancel not answered")
	}
	if err := old.Reply(5, []byte("late")); err == nil {
		t.Error("late reply of a canceled request accepted")
	}
	if err := peer.Send(Msg{Kind: 5, ID: 7}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-m.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("reused request ID accepted")
	}
	for v := range msgs {
		if string(v.Payload) == "late" {
			t.Error("late reply reached the peer")
		}
	}
}

// Calls racing their deadline against the reply never leave the call
// table charged.
func TestCallCancelRaceRestoresCapacity(t *testing.T) {
	a, b := net.Pipe()
	x := NewMux(NewStreamConn(a), nil, MuxOptions{MaxCalls: 64})
	y := NewMux(NewStreamConn(b), func(m Msg, r Responder) { r.Reply(m.Kind, nil) }, MuxOptions{})
	defer x.Close()
	defer y.Close()
	var wg sync.WaitGroup
	for i := 0; i < 2000; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), time.Duration(i%50)*time.Microsecond)
			defer cancel()
			x.Call(ctx, 1, nil)
		}(i)
		if i%32 == 31 {
			wg.Wait()
		}
	}
	wg.Wait()
	deadline := time.Now().Add(2 * time.Second)
	for {
		x.mu.Lock()
		n := len(x.calls)
		x.mu.Unlock()
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d calls still charged after all completed", n)
		}
		time.Sleep(10 * time.Millisecond)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := x.Call(ctx, 1, nil); err != nil {
		t.Fatal("call after the race:", err)
	}
}

// Closing a stream body at once queues the cancel before credits the
// reader already owes; those late credits must not fail the connection.
func TestStreamCloseBeforeCredit(t *testing.T) {
	a, b := net.Pipe()
	x := NewMux(NewStreamConn(a), nil, MuxOptions{})
	y := NewMux(NewStreamConn(b), func(m Msg, r Responder) {
		s := r.Stream()
		<-r.Canceled()
		s.Close(nil)
	}, MuxOptions{})
	defer x.Close()
	defer y.Close()
	for i := 0; i < 2000; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, body, err := x.CallStream(ctx, 1, nil)
		cancel()
		if err != nil {
			t.Fatalf("iteration %d: %v", i, err)
		}
		body.Close()
	}
}

// A credit after the cancel that retired its stream is a protocol error:
// the mux never sends one (credits and cancel are ordered).
func TestCreditAfterCancelFails(t *testing.T) {
	a, b := net.Pipe()
	m := NewMux(NewStreamConn(a), func(_ Msg, r Responder) {
		s := r.Stream()
		s.Write([]byte("x"))
		<-r.Canceled()
		s.Close(nil)
	}, MuxOptions{})
	defer m.Close()
	peer := NewStreamConn(b)
	defer peer.Close()
	if err := peer.Send(Msg{Kind: 1, ID: 1}); err != nil {
		t.Fatal(err)
	}
	// As a real caller: cancel only once the stream has started.
	if v, err := peer.Recv(); err != nil || v.Flags&FlagMore == 0 {
		t.Fatal("no stream data:", v, err)
	}
	go func() {
		for {
			if _, err := peer.Recv(); err != nil {
				return
			}
		}
	}()
	credit := []byte{1, 0, 0, 0}
	for _, v := range []Msg{{Flags: FlagCancel, ID: 1}, {Flags: flagCredit, ID: 1, Payload: credit}} {
		if err := peer.Send(v); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-m.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("credit after the cancel accepted")
	}
}

// Credits for IDs below the last request that were never streams (skipped
// IDs, finished unary requests) still fail the connection.
func TestCreditForNonStreamFails(t *testing.T) {
	for _, name := range []string{"skipped", "unary"} {
		t.Run(name, func(t *testing.T) {
			a, b := net.Pipe()
			m := NewMux(NewStreamConn(a), func(_ Msg, r Responder) { r.Reply(1, nil) }, MuxOptions{})
			defer m.Close()
			peer := NewStreamConn(b)
			defer peer.Close()
			go func() {
				for {
					if _, err := peer.Recv(); err != nil {
						return
					}
				}
			}()
			msgs := []Msg{{Kind: 1, ID: 2}}
			if name == "unary" {
				msgs = []Msg{{Kind: 1, ID: 1}}
			}
			msgs = append(msgs, Msg{Flags: flagCredit, ID: 1, Payload: []byte{1, 0, 0, 0}})
			for _, v := range msgs {
				if err := peer.Send(v); err != nil {
					t.Fatal(err)
				}
				time.Sleep(20 * time.Millisecond)
			}
			select {
			case <-m.Done():
			case <-time.After(2 * time.Second):
				t.Fatal("credit for a request that was never a stream accepted")
			}
		})
	}
}

// An oversized reply is refused without retiring the request: a smaller
// error still reaches the caller.
func TestOversizeReplyThenError(t *testing.T) {
	a, b := net.Pipe()
	x := NewMux(NewStreamConn(a), nil, MuxOptions{})
	y := NewMux(NewStreamConn(b), func(m Msg, r Responder) {
		if r.Reply(1, make([]byte, MaxMsg)) == nil {
			return
		}
		r.Error("too big")
	}, MuxOptions{})
	defer x.Close()
	defer y.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := x.Call(ctx, 1, nil); err == nil || err.Error() != "too big" {
		t.Fatalf("got %v, want the fallback error", err)
	}
}

// Readers racing Close never send a credit after the cancel (the peer
// would fail the connection): many reading streams closed mid-read.
func TestCreditsNeverFollowCancel(t *testing.T) {
	a, b := net.Pipe()
	x := NewMux(NewStreamConn(a), nil, MuxOptions{})
	y := NewMux(NewStreamConn(b), func(m Msg, r Responder) {
		s := r.Stream()
		for {
			if _, err := s.Write(make([]byte, 512)); err != nil {
				return
			}
			select {
			case <-r.Canceled():
				s.Close(nil)
				return
			default:
			}
		}
	}, MuxOptions{})
	defer x.Close()
	defer y.Close()
	for i := 0; i < 300; i++ {
		_, body, err := x.CallStream(context.Background(), 1, nil)
		if err != nil {
			t.Fatalf("iteration %d: %v", i, err)
		}
		done := make(chan struct{})
		go func() {
			buf := make([]byte, 100)
			for {
				if _, err := body.Read(buf); err != nil {
					close(done)
					return
				}
			}
		}()
		time.Sleep(time.Duration(i%7) * 50 * time.Microsecond)
		body.Close()
		<-done
	}
}

// Reading a stream with a tiny buffer must not send one credit per Read
// (the control queue is bounded and fills).
func TestSmallReads(t *testing.T) {
	a, b := net.Pipe()
	const total = 4 << 20
	x := NewMux(NewStreamConn(a), nil, MuxOptions{})
	y := NewMux(NewStreamConn(b), func(m Msg, r Responder) {
		s := r.Stream()
		chunk := make([]byte, 1024)
		for sent := 0; sent < total; sent += len(chunk) {
			if _, err := s.Write(chunk); err != nil {
				return
			}
		}
		s.Close(nil)
	}, MuxOptions{})
	defer x.Close()
	defer y.Close()
	_, body, err := x.CallStream(context.Background(), 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	buf := make([]byte, 7)
	got := 0
	for {
		n, err := body.Read(buf)
		got += n
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("after %d bytes: %v", got, err)
		}
	}
	if got != total {
		t.Fatalf("read %d bytes, want %d", got, total)
	}
}
