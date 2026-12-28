// Package host is the browser's side of a tab process
// (docs/tab-isolation.md): it starts the sandboxed tab, answers its
// network requests through tabproc/broker and copies its frames out of
// the shared memory. Everything the tab sends is untrusted: a protocol
// violation kills the tab.
package host

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"net/url"
	"os"
	"sync"

	"browser/netload"
	"browser/platform"
	"browser/platform/helper"
	"browser/platform/sandbox"
	"browser/tabproc"
	"browser/tabproc/broker"
	"browser/tabproc/frames"
	"browser/tabproc/proto"
	"browser/tabproc/wire"
)

// Options describe a tab.
type Options struct {
	W, H      int     // viewport in device pixels
	DPR       float64 // 0: 1
	Scripting bool
	// Loader performs the tab's requests (with the profile's cookies,
	// cache and policies); it must not be a remote loader.
	Loader *netload.Loader
	// OnFrame receives each new frame: img is the browser's own copy,
	// valid until the next call; dirty is what changed. Calls never
	// overlap, and must return quickly: the tab's other messages wait.
	OnFrame func(img *image.RGBA, dirty image.Rectangle)
	// OnState receives the tab's title, URL and loading state (claims
	// of the tab; the broker's records are the authority).
	OnState func(proto.State)
	Shm     int64 // 0: tabproc.DefaultShm
	Require sandbox.Level
	Stderr  *os.File
	Test    *helper.TestOptions // tests only
}

// Tab is a running tab process.
type Tab struct {
	o    Options
	proc *tabproc.Proc
	mux  *wire.Mux
	net  *broker.Net

	frameMu  sync.Mutex
	consumer *frames.Consumer
	layout   frames.Layout
	epoch    uint32
	nextGen  uint64
	waiting  map[uint64]frameNote // announces ahead of nextGen (at most 2)
	img      *image.RGBA

	stateMu  sync.Mutex
	stateSeq uint64
	closed   bool // no OnState after Close

	closeOnce sync.Once
	err       error
	errMu     sync.Mutex
}

type frameNote struct{ a frames.Announce }

// Start launches a tab process and starts its page.
func Start(o Options) (*Tab, error) {
	if o.Loader == nil || o.Loader.Remote != nil {
		return nil, errors.New("host: need a local loader")
	}
	if o.DPR == 0 {
		o.DPR = 1
	}
	if o.Shm == 0 {
		o.Shm = tabproc.DefaultShm
	}
	proc, err := tabproc.Spawn(tabproc.SpawnOptions{ShmSize: o.Shm, Require: o.Require, Stderr: o.Stderr, Test: o.Test})
	if err != nil {
		return nil, err
	}
	t := &Tab{o: o, proc: proc, net: broker.NewNet(nil, o.Loader), waiting: map[uint64]frameNote{}}
	// One worker keeps the tab's messages in order; no handler blocks
	// (fetches run on their own goroutines, bounded by MaxStreams).
	t.mux = wire.NewMux(wire.NewMsgConn(proc.Conn), t.handle, wire.MuxOptions{Workers: 1, Queue: 1024, MaxStreams: 512})
	go func() {
		select {
		case <-t.mux.Done():
			t.fail(errors.New("host: tab connection closed"))
		case <-proc.Done():
			t.fail(errors.New("host: tab process exited"))
		}
	}()
	l, err := frames.Plan(int64(len(proc.Shm)), o.W, o.H)
	if err != nil {
		t.Close()
		return nil, fmt.Errorf("host: frame layout: %w", err)
	}
	t.setLayout(l, 0)
	ctx, cancel := context.WithTimeout(context.Background(), readyTimeout)
	defer cancel()
	in := proto.Init{W: o.W, H: o.H, DPR: o.DPR, Scripting: o.Scripting, Layout: l}
	if _, err := t.mux.Call(ctx, proto.KInit, in.Encode()); err != nil {
		t.Close()
		return nil, fmt.Errorf("host: start page: %w", err)
	}
	return t, nil
}

const readyTimeout = 10e9 // 10 s

func (t *Tab) setLayout(l frames.Layout, epoch uint32) {
	t.frameMu.Lock()
	t.layout, t.epoch = l, epoch
	t.consumer = frames.NewConsumer(t.proc.Shm, l)
	t.nextGen = 1
	clear(t.waiting)
	t.img = image.NewRGBA(image.Rect(0, 0, l.W, l.H))
	t.frameMu.Unlock()
}

// fail records why the tab ended and kills it.
func (t *Tab) fail(err error) {
	t.errMu.Lock()
	if t.err == nil {
		t.err = err
	}
	t.errMu.Unlock()
	t.proc.Kill()
}

// Err is why the tab ended, nil while it runs.
func (t *Tab) Err() error {
	t.errMu.Lock()
	defer t.errMu.Unlock()
	return t.err
}

// Done is closed when the tab process has exited.
func (t *Tab) Done() <-chan struct{} { return t.proc.Done() }

// Kill ends the tab process (a hung or misbehaving tab); Close still
// releases it.
func (t *Tab) Kill() { t.fail(errors.New("host: killed")) }

// Pid is the tab process's ID.
func (t *Tab) Pid() int { return t.proc.Pid }

// Close ends the tab and releases its memory. It waits for a callback
// in progress, and no callback runs after it returns, so it must not be
// called from OnFrame or OnState.
func (t *Tab) Close() {
	t.closeOnce.Do(func() {
		t.fail(errors.New("host: closed"))
		t.mux.Close()
		<-t.proc.Done()
		// Callbacks may still be running on the mux worker: the locks
		// wait for them, and the flag stops later ones (and any reading
		// of the mapping once it is gone).
		t.frameMu.Lock()
		t.consumer = nil // frame() stops on it
		t.frameMu.Unlock()
		t.stateMu.Lock()
		t.closed = true
		t.stateMu.Unlock()
		t.proc.Close()
	})
}

// Navigate loads u in the tab as a browser-initiated navigation (the
// address bar): it gets the broker's one-use token for exactly that URL.
func (t *Tab) Navigate(u string) error {
	pu, err := url.Parse(u)
	if err != nil {
		return err
	}
	var tok uint64
	if pu.Scheme == "http" || pu.Scheme == "https" {
		tok = t.net.IssueNavToken(pu)
		if tok == 0 {
			return broker.ErrDenied
		}
		u = pu.String()
	}
	return t.mux.Notify(proto.KNavigate, proto.Navigate{URL: u, Token: tok}.Encode())
}

// SetVisible tells the tab whether it is shown (a hidden page stops
// animating and painting).
func (t *Tab) SetVisible(v bool) error { return t.mux.Notify(proto.KVisible, proto.EncodeFlag(v)) }

// Trim asks the tab to release what it can rebuild (frames, tiles,
// caches; with images, decoded images too) and return it to the system.
// For a hidden tab, or under memory pressure.
func (t *Tab) Trim(images bool) error { return t.mux.Notify(proto.KTrim, proto.EncodeFlag(images)) }

// SendInput forwards a mouse, wheel or key event; others are dropped.
func (t *Tab) SendInput(ev platform.Event) error {
	b := proto.EncodeInput(ev)
	if b == nil {
		return nil
	}
	return t.mux.Notify(proto.KInput, b)
}

// Resize changes the viewport (device pixels).
func (t *Tab) Resize(ctx context.Context, w, h int) error {
	l, err := frames.Plan(int64(len(t.proc.Shm)), w, h)
	if err != nil {
		return err
	}
	t.frameMu.Lock()
	epoch := t.epoch + 1
	t.frameMu.Unlock()
	// The new layout is in use as soon as the tab has it: frames of the
	// old one still in flight carry the old epoch.
	t.setLayout(l, epoch)
	_, err = t.mux.Call(ctx, proto.KResize, proto.Resize{W: w, H: h, Layout: l}.Encode())
	return err
}

func (t *Tab) handle(m wire.Msg, r wire.Responder) {
	switch m.Kind {
	case proto.KFrame:
		epoch, a, err := proto.DecodeFrame(m.Payload)
		if err != nil {
			t.fail(fmt.Errorf("host: bad frame: %w", err))
			return
		}
		t.frame(epoch, a)
	case proto.KState:
		st, seq, err := proto.DecodeState(m.Payload)
		if err != nil {
			t.fail(fmt.Errorf("host: bad state: %w", err))
			return
		}
		t.stateMu.Lock()
		newer := seq > t.stateSeq && !t.closed
		if newer {
			t.stateSeq = seq
			if t.o.OnState != nil {
				t.o.OnState(st)
			}
		}
		t.stateMu.Unlock()
	case proto.KFetch:
		q, err := proto.DecodeRequest(m.Payload)
		if err != nil {
			t.fail(fmt.Errorf("host: bad request: %w", err))
			return
		}
		s := r.Stream()
		go t.fetch(q, s, r.Canceled())
	default:
		t.fail(fmt.Errorf("host: unexpected message kind %d", m.Kind))
	}
}

// frame copies an announced frame out of the shared memory, in
// generation order (notifications can be handled out of order; the tab
// has at most two frames in flight).
func (t *Tab) frame(epoch uint32, a frames.Announce) {
	t.frameMu.Lock()
	defer t.frameMu.Unlock()
	if t.consumer == nil {
		return
	}
	if epoch != t.epoch {
		if epoch > t.epoch {
			go t.fail(errors.New("host: frame of a future layout"))
		}
		return // a frame of an earlier layout: gone with it
	}
	if a.Gen < t.nextGen || a.Gen > t.nextGen+1 {
		go t.fail(errors.New("host: frame out of sequence"))
		return
	}
	t.waiting[a.Gen] = frameNote{a}
	for {
		n, ok := t.waiting[t.nextGen]
		if !ok {
			return
		}
		delete(t.waiting, t.nextGen)
		t.nextGen++
		pix, dmg, err := t.consumer.Accept(n.a)
		if err != nil {
			go t.fail(fmt.Errorf("host: bad frame: %w", err))
			return
		}
		// Copy the damage only: the rest of t.img is the previous frame,
		// which this slot's pixels may not have (the producer copies a
		// slot's pending damage only).
		stride := t.layout.Stride
		for y := dmg.Min.Y; y < dmg.Max.Y; y++ {
			off := y*stride + dmg.Min.X*4
			copy(t.img.Pix[t.img.PixOffset(dmg.Min.X, y):], pix[off:off+dmg.Dx()*4])
		}
		gen := t.consumer.Release(n.a.Slot)
		t.mux.Notify(proto.KFrameAck, proto.FrameAck{Slot: n.a.Slot, Gen: gen}.Encode())
		if t.o.OnFrame != nil && !dmg.Empty() {
			t.o.OnFrame(t.img, dmg)
		}
	}
}

// fetch performs a tab's request and streams the head and body back.
func (t *Tab) fetch(q broker.NetRequest, s wire.StreamWriter, canceled <-chan struct{}) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-canceled:
			cancel()
		case <-ctx.Done():
		}
	}()
	resp, body, err := t.net.Do(ctx, q)
	if body != nil {
		defer body.Close()
	}
	if err != nil {
		s.Close(err)
		return
	}
	if resp == nil {
		s.Close(errors.New("host: no response"))
		return
	}
	head := proto.EncodeHead(resp, body == nil)
	if head == nil {
		s.Close(errors.New("host: response head too large"))
		return
	}
	if _, err := s.Write(binary.LittleEndian.AppendUint32(nil, uint32(len(head)))); err != nil {
		return
	}
	if _, err := s.Write(head); err != nil {
		return
	}
	if body == nil {
		if len(resp.Body) > 0 {
			if _, err := s.Write(resp.Body); err != nil {
				return
			}
		}
		s.Close(nil)
		return
	}
	for {
		b, err := body.Next()
		if len(b) > 0 {
			if _, werr := s.Write(b); werr != nil {
				return
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				err = nil
			}
			s.Close(err)
			return
		}
	}
}
