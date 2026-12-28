package wire

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"sync"
	"sync/atomic"
)

// maxQueuedBytes bounds the outgoing messages waiting for the writer. A
// peer that stops reading fills it and the connection fails instead of
// blocking a caller or growing memory.
const maxQueuedBytes = 8 << 20

type Handler func(Msg, Responder)
type Responder interface {
	Reply(Kind, []byte) error
	Error(string) error
	Stream() StreamWriter
	Canceled() <-chan struct{}
}
type StreamWriter interface {
	Write([]byte) (int, error)
	Close(error) error
}
type MuxOptions struct{ MaxCalls, Queue, Workers, MaxStreams, Window int }
type Mux struct {
	controls chan Msg
	c        Conn
	h        Handler
	o        MuxOptions
	mu       sync.Mutex
	// reqMu keeps request IDs in wire order: the peer requires them to
	// increase, so an ID is taken and queued under one lock.
	reqMu    sync.Mutex
	next     uint64
	calls    map[uint64]*call
	incoming map[uint64]*response
	// live holds every admitted request and notification until its
	// handler returns (and streams until the caller ends them), so that
	// Close cancels all of them.
	live   map[*response]struct{}
	lastIn uint64 // highest request ID admitted: IDs must increase
	q      chan *response
	queued atomic.Int64 // payload bytes in controls
	done   chan struct{}
	once   sync.Once
}

type call struct {
	abandoned bool
	reply     chan Msg
	s         *body
}

func NewMux(c Conn, h Handler, o MuxOptions) *Mux {
	norm := func(v, d, max int) int {
		if v <= 0 {
			return d
		}
		if v > max {
			return max
		}
		return v
	}
	o.MaxCalls = norm(o.MaxCalls, 1024, 1024)
	o.Queue = norm(o.Queue, 64, 1024)
	o.Workers = norm(o.Workers, 4, 32)
	o.MaxStreams = norm(o.MaxStreams, 64, 1024)
	o.Window = norm(o.Window, 64<<10, MaxMsg-12)
	m := &Mux{controls: make(chan Msg, 1024), c: c, h: h, o: o, calls: make(map[uint64]*call), incoming: make(map[uint64]*response), live: make(map[*response]struct{}), q: make(chan *response, o.Queue), done: make(chan struct{})}
	for i := 0; i < o.Workers; i++ {
		go func() {
			for {
				select {
				case r := <-m.q:
					if m.h != nil {
						m.h(r.req, r)
					}
					m.mu.Lock()
					if r.s == nil {
						delete(m.live, r)
					}
					m.mu.Unlock()
				case <-m.done:
					return
				}
			}
		}()
	}
	go func() {
		for {
			select {
			case v := <-m.controls:
				err := m.send(v)
				m.queued.Add(-int64(len(v.Payload)))
				if err != nil {
					return
				}
			case <-m.done:
				return
			}
		}
	}()
	go m.read()
	return m
}
func (m *Mux) Done() <-chan struct{} { return m.done }
func (m *Mux) Close() error {
	m.once.Do(func() {
		close(m.done)
		m.c.Close()
		m.mu.Lock()
		for _, r := range m.incoming {
			r.cancel()
		}
		for r := range m.live {
			r.cancel()
		}
		m.mu.Unlock()
	})
	return nil
}
func (m *Mux) send(v Msg) error {
	select {
	case <-m.done:
		return ErrClosed
	default:
	}
	if e := m.c.Send(v); e != nil {
		m.Close()
		return e
	}
	return nil
}

// Notify queues a notification; it never blocks on the peer.
func (m *Mux) Notify(k Kind, p []byte) error { return m.control(Msg{Kind: k, Payload: p}) }
func (m *Mux) Call(ctx context.Context, k Kind, p []byte) (Msg, error) {
	v, b, e := m.CallStream(ctx, k, p)
	if b != nil {
		b.Close()
		return Msg{}, ErrProtocol
	}
	return v, e
}
func (m *Mux) CallStream(ctx context.Context, k Kind, p []byte) (Msg, io.ReadCloser, error) {
	m.reqMu.Lock()
	m.mu.Lock()
	if len(m.calls) >= m.o.MaxCalls || m.next == ^uint64(0) {
		m.mu.Unlock()
		m.reqMu.Unlock()
		return Msg{}, nil, ErrProtocol
	}
	m.next++
	id := m.next
	c := &call{reply: make(chan Msg, 1)}
	m.calls[id] = c
	m.mu.Unlock()
	cleanup := func() { m.mu.Lock(); delete(m.calls, id); m.mu.Unlock() }
	e := m.control(Msg{Kind: k, ID: id, Payload: p})
	m.reqMu.Unlock()
	if e != nil {
		cleanup()
		return Msg{}, nil, e
	}
	var v Msg
	select {
	case v = <-c.reply:
	case <-ctx.Done():
		m.mu.Lock()
		select {
		case v = <-c.reply: // the reply won the race: deliver it
			m.mu.Unlock()
		default:
			c.abandoned = true
			m.mu.Unlock()
			m.control(Msg{Flags: FlagCancel, ID: id})
			return Msg{}, nil, ctx.Err()
		}
	case <-m.done:
		cleanup()
		return Msg{}, nil, ErrClosed
	}
	if v.Flags&FlagMore != 0 {
		b := c.s
		go func() {
			select {
			case <-ctx.Done():
				b.Close()
			case <-b.done:
			case <-m.done:
			}
		}()
		return v, b, nil
	}
	cleanup()
	if v.Flags&FlagError != 0 {
		return v, nil, errors.New(string(v.Payload))
	}
	return v, nil, nil
}
func (m *Mux) read() {
	defer m.Close()
	for {
		v, e := m.c.Recv()
		if e != nil {
			return
		}
		m.mu.Lock()
		bad := false
		var canceled *response
		switch {
		case v.Flags == flagCredit:
			r := m.incoming[v.ID]
			if r == nil || r.s == nil || len(v.Payload) != 4 {
				bad = true
				break
			}
			n := int(binary.LittleEndian.Uint32(v.Payload))
			r.s.mu.Lock()
			if n <= 0 || n > m.o.Window-r.s.credit {
				bad = true
			} else {
				r.s.credit += n
				select {
				case r.s.wake <- struct{}{}:
				default:
				}
			}
			r.s.mu.Unlock()
		case v.Flags == FlagCancel:
			r := m.incoming[v.ID]
			if r != nil {
				r.cancel()
				delete(m.incoming, v.ID)
				delete(m.live, r)
				canceled = r
			}
		case v.Flags&FlagReply != 0:
			c := m.calls[v.ID]
			if c == nil || v.Flags & ^uint16(FlagReply|FlagMore|FlagError) != 0 || v.Flags&(FlagError|FlagMore) == FlagError|FlagMore {
				bad = true
				break
			}
			if c.abandoned {
				if v.Flags&FlagMore == 0 {
					delete(m.calls, v.ID)
				}
				break
			}
			if c.s != nil {
				bad = !c.s.push(v)
				break
			}
			if len(c.reply) != 0 {
				bad = true
				break
			}
			if v.Flags&FlagMore != 0 {
				count := 0
				for _, x := range m.calls {
					if x.s != nil {
						count++
					}
				}
				if count >= m.o.MaxStreams {
					bad = true
					break
				}
				c.s = &body{m: m, id: v.ID, wake: make(chan struct{}, 1), done: make(chan struct{})}
			}
			c.reply <- v
		case v.Flags == 0:
			// Request IDs only increase, so a late reply of a canceled
			// handler can never be taken for a newer request.
			if v.ID != 0 && v.ID <= m.lastIn || len(m.incoming) >= m.o.MaxCalls || len(m.live) >= m.o.MaxCalls+m.o.Queue {
				bad = true
				break
			}
			r := &response{m: m, req: v, done: make(chan struct{})}
			if v.ID != 0 {
				m.lastIn = v.ID
				m.incoming[v.ID] = r
			}
			m.live[r] = struct{}{}
			select {
			case m.q <- r:
			default:
				bad = true
			}
		default:
			bad = true
		}
		m.mu.Unlock()
		if bad {
			return
		}
		if canceled != nil {
			// Answer the cancel so the caller can retire the call; the
			// handler's own later reply, if any, is dropped.
			canceled.emit(Msg{Kind: canceled.req.Kind, Flags: FlagReply | FlagError, ID: canceled.req.ID, Payload: []byte("canceled")}, true)
		}
		if v.Flags == FlagReply|FlagMore {
			m.mu.Lock()
			c := m.calls[v.ID]
			initial := c != nil && c.s != nil && !c.s.started
			if initial {
				c.s.started = true
			}
			m.mu.Unlock()
			if initial {
				if c.s.credit(m.o.Window) != nil {
					return
				}
			}
		}
	}
}

type response struct {
	m    *Mux
	req  Msg
	done chan struct{}
	once sync.Once
	mu   sync.Mutex
	sent bool // first reply (or stream start) sent
	term bool // terminal message sent: nothing more may follow
	s    *sender
}

// emit queues a message of this response. After the terminal message
// (reply, error, end of stream, or the Mux's answer to a cancel) it sends
// nothing, so the caller never sees traffic for a retired call.
func (r *response) emit(v Msg, terminal bool) error {
	if len(v.Payload) > MaxMsg-12 {
		// Refused before any state changes: the handler can still send a
		// smaller reply or error, and a cancel is still answered.
		return ErrProtocol
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.term {
		return ErrClosed
	}
	if terminal {
		r.term = true
	}
	return r.m.control(v)
}

func (r *response) cancel()                   { r.once.Do(func() { close(r.done) }) }
func (r *response) Canceled() <-chan struct{} { return r.done }
func (r *response) finish(k Kind, p []byte, f uint16) error {
	if len(p) > MaxMsg-12 {
		return ErrProtocol
	}
	r.mu.Lock()
	if r.sent || r.req.ID == 0 {
		r.mu.Unlock()
		return ErrProtocol
	}
	r.sent = true
	r.mu.Unlock()
	// Stream state remains until cancellation to accept credit after EOF.
	e := r.emit(Msg{Kind: k, Flags: FlagReply | f, ID: r.req.ID, Payload: p}, f&FlagMore == 0)
	if f&FlagMore == 0 {
		r.m.mu.Lock()
		if r.m.incoming[r.req.ID] == r {
			delete(r.m.incoming, r.req.ID)
		}
		r.m.mu.Unlock()
	}
	return e
}
func (r *response) Reply(k Kind, p []byte) error { return r.finish(k, p, 0) }
func (r *response) Error(s string) error         { return r.finish(r.req.Kind, []byte(s), FlagError) }
func (r *response) Stream() StreamWriter {
	r.m.mu.Lock()
	count := 0
	for _, v := range r.m.incoming {
		if v.s != nil {
			count++
		}
	}
	if count >= r.m.o.MaxStreams || r.s != nil {
		r.m.mu.Unlock()
		return &sender{r: r, err: ErrProtocol}
	}
	r.s = &sender{r: r, wake: make(chan struct{}, 1)}
	s := r.s
	r.m.mu.Unlock()
	s.err = r.finish(r.req.Kind, nil, FlagMore)
	return s
}

type sender struct {
	r       *response
	mu      sync.Mutex
	writeMu sync.Mutex
	credit  int
	wake    chan struct{}
	err     error
	closed  bool
}

func (s *sender) Write(p []byte) (int, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	n := 0
	for len(p) > 0 {
		if s.err != nil {
			return n, s.err
		}
		if s.closed {
			return n, ErrClosed
		}
		select {
		case <-s.r.done:
			return n, context.Canceled
		default:
		}
		s.mu.Lock()
		k := len(p)
		if k > s.credit {
			k = s.credit
		}
		s.credit -= k
		s.mu.Unlock()
		if k == 0 {
			select {
			case <-s.wake:
				continue
			case <-s.r.done:
				return n, context.Canceled
			case <-s.r.m.done:
				return n, ErrClosed
			}
		}
		if e := s.r.emit(Msg{ID: s.r.req.ID, Flags: FlagReply | FlagMore, Payload: p[:k]}, false); e != nil {
			return n, e
		}
		n += k
		p = p[k:]
	}
	return n, nil
}
func (s *sender) Close(e error) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.closed {
		return ErrClosed
	}
	s.closed = true
	v := Msg{ID: s.r.req.ID, Flags: FlagReply}
	if e != nil {
		v.Flags |= FlagError
		v.Payload = []byte(e.Error())
	}
	return s.r.emit(v, true)
}

type body struct {
	m       *Mux
	id      uint64
	mu      sync.Mutex
	buf     []byte
	ended   bool
	err     error
	wake    chan struct{}
	done    chan struct{}
	once    sync.Once
	started bool
	// sendMu orders the body's credits and its cancel on the wire: no
	// credit follows the cancel, so the peer, which retires the stream
	// on the cancel, never sees a credit for a stream it no longer has
	// (which fails the connection).
	sendMu    sync.Mutex
	canceling bool
	owed      int // bytes read but not yet credited (under sendMu)
}

// returnWindow credits read bytes in batches: once a quarter of the
// window is owed, or when the buffer is empty (the peer may be waiting
// for window). One credit per Read would let small reads fill the
// bounded control queue and fail the connection.
func (b *body) returnWindow(n int, drained bool) error {
	b.sendMu.Lock()
	b.owed += n
	if !drained && b.owed < b.m.o.Window/4 {
		b.sendMu.Unlock()
		return nil
	}
	owed := b.owed
	b.owed = 0
	b.sendMu.Unlock()
	return b.credit(owed)
}

// credit returns n bytes of window to the peer, unless the body is
// canceled.
func (b *body) credit(n int) error {
	b.sendMu.Lock()
	defer b.sendMu.Unlock()
	if b.canceling {
		return nil
	}
	return b.m.control(Msg{ID: b.id, Flags: flagCredit, Payload: binary.LittleEndian.AppendUint32(nil, uint32(n))})
}

func (b *body) push(v Msg) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ended || (v.Flags&FlagMore != 0 && len(v.Payload) > b.m.o.Window-len(b.buf)) || (v.Flags&FlagMore == 0 && v.Flags&FlagError == 0 && len(v.Payload) != 0) {
		return false
	}
	if v.Flags&FlagMore == 0 {
		b.ended = true
		if v.Flags&FlagError != 0 {
			b.err = errors.New(string(v.Payload))
		}
	} else {
		b.buf = append(b.buf, v.Payload...)
	}
	select {
	case b.wake <- struct{}{}:
	default:
	}
	return true
}
func (b *body) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for {
		b.mu.Lock()
		n := copy(p, b.buf)
		b.buf = b.buf[n:]
		drained := len(b.buf) == 0
		end, e := b.ended, b.err
		b.mu.Unlock()
		if n > 0 {
			return n, b.returnWindow(n, drained)
		}
		if end {
			b.Close()
			if e != nil {
				return 0, e
			}
			return 0, io.EOF
		}
		select {
		case <-b.wake:
		case <-b.done:
			return 0, ErrClosed
		case <-b.m.done:
			return 0, ErrClosed
		}
	}
}
func (b *body) Close() error {
	b.once.Do(func() {
		close(b.done)
		b.m.mu.Lock()
		if c := b.m.calls[b.id]; c != nil {
			c.abandoned = true
			b.mu.Lock()
			if b.ended {
				delete(b.m.calls, b.id)
			}
			b.mu.Unlock()
		}
		b.m.mu.Unlock()
		b.sendMu.Lock()
		b.canceling = true
		b.m.control(Msg{ID: b.id, Flags: FlagCancel})
		b.sendMu.Unlock()
	})
	return nil
}

func (m *Mux) control(v Msg) error {
	if len(v.Payload) > MaxMsg-12 {
		return ErrProtocol
	}
	v.Payload = append([]byte(nil), v.Payload...)
	n := int64(len(v.Payload))
	if m.queued.Add(n) > maxQueuedBytes {
		m.queued.Add(-n)
		m.Close()
		return ErrProtocol
	}
	select {
	case <-m.done:
		m.queued.Add(-n)
		return ErrClosed
	case m.controls <- v:
		return nil
	default:
		m.queued.Add(-n)
		m.Close()
		return ErrProtocol
	}
}
