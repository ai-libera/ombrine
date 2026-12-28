// Package tab is the tab process's side of docs/tab-isolation.md: it runs
// one engine.Page inside the sandbox, sends its frames through the shared
// memory and asks the browser for every network request. Importing it
// installs its entry point in tabproc.
package tab

import (
	"context"
	"encoding/binary"
	"errors"
	"image"
	"io"
	"runtime/debug"
	"sync"

	"browser/engine"
	"browser/netload"
	"browser/platform"
	"browser/platform/sandbox"
	"browser/tabproc"
	"browser/tabproc/broker"
	"browser/tabproc/frames"
	"browser/tabproc/proto"
	"browser/tabproc/wire"
)

func init() { tabproc.SetMain(Main) }

// Main serves the browser until the connection ends.
func Main(c *sandbox.Child) {
	t := &tab{shm: c.Shm, kick: make(chan struct{}, 1), stop: make(chan struct{})}
	// One worker: navigations and input events must keep their order,
	// and every handler here returns at once.
	t.mux = wire.NewMux(wire.NewMsgConn(c.Conn), t.handle, wire.MuxOptions{Workers: 1, Queue: 1024})
	if err := c.Ready(nil); err != nil {
		c.Fail(err)
	}
	go t.publish()
	<-t.mux.Done()
	close(t.stop)
	t.mu.Lock()
	p := t.page
	t.mu.Unlock()
	if p != nil {
		p.Abandon()
	}
}

// navToken is the browser's token for one navigation it asked for.
type navToken struct {
	url string
	tok uint64
}

// maxNavTokens bounds the navigations remembered (the browser's tokens
// are one-use: an unused one is just forgotten).
const maxNavTokens = 16

type tab struct {
	shm  []byte
	mux  *wire.Mux
	kick chan struct{}
	stop chan struct{}

	mu        sync.Mutex
	page      *engine.Page
	producer  *frames.Producer
	epoch     uint32
	dirty     bool       // a frame since the last publication
	navTokens []navToken // the browser's navigations, newest last
	state     proto.State
	seq       uint64
	top       uint64 // the browser's ID of the current top-level document
}

func (t *tab) handle(m wire.Msg, r wire.Responder) {
	switch m.Kind {
	case proto.KInit:
		in, err := proto.DecodeInit(m.Payload, int64(len(t.shm)))
		if err != nil {
			r.Error(err.Error())
			return
		}
		if err := t.start(in); err != nil {
			r.Error(err.Error())
			return
		}
		r.Reply(proto.KInit, nil)
	case proto.KResize:
		rs, err := proto.DecodeResize(m.Payload, int64(len(t.shm)))
		t.mu.Lock()
		p := t.page
		if err == nil && p != nil {
			t.epoch++
			t.producer = frames.NewProducer(t.shm, rs.Layout)
			t.dirty = true
		}
		t.mu.Unlock()
		if err != nil || p == nil {
			r.Error("bad resize")
			return
		}
		p.SendInput(platform.ResizeEvent{W: rs.W, H: rs.H})
		r.Reply(proto.KResize, nil)
		t.poke()
	case proto.KNavigate:
		nv, err := proto.DecodeNavigate(m.Payload)
		t.mu.Lock()
		p := t.page
		if err == nil && nv.Token != 0 {
			if len(t.navTokens) == maxNavTokens {
				t.navTokens = t.navTokens[1:]
			}
			t.navTokens = append(t.navTokens, navToken{nv.URL, nv.Token})
		}
		t.mu.Unlock()
		if err == nil && p != nil {
			p.Navigate(nv.URL)
		}
	case proto.KInput:
		ev, err := proto.DecodeInput(m.Payload)
		t.mu.Lock()
		p := t.page
		t.mu.Unlock()
		if err == nil && p != nil {
			p.SendInput(ev)
		}
	case proto.KVisible:
		v, err := proto.DecodeFlag(m.Payload)
		t.mu.Lock()
		p := t.page
		t.mu.Unlock()
		if err == nil && p != nil {
			p.SetVisible(v)
		}
	case proto.KTrim:
		images, err := proto.DecodeFlag(m.Payload)
		t.mu.Lock()
		p, pr := t.page, t.producer
		t.mu.Unlock()
		if err == nil && p != nil {
			// The engine drops frames, tiles and caches; the frame slots
			// go back to the system (the next frame is then complete),
			// and so does the freed heap: the scavenger alone would keep
			// it for minutes.
			p.TrimMemory(images)
			if pr != nil {
				pr.Release()
			}
			go debug.FreeOSMemory()
		}
	case proto.KFrameAck:
		a, err := proto.DecodeFrameAck(m.Payload)
		t.mu.Lock()
		if err == nil && t.producer != nil {
			t.producer.Ack(a.Slot, a.Gen)
		}
		t.mu.Unlock()
		t.poke()
	default:
		r.Error("unknown message")
	}
}

func (t *tab) start(in proto.Init) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.page != nil {
		return errors.New("tab: already started")
	}
	t.producer = frames.NewProducer(t.shm, in.Layout)
	loader := &netload.Loader{Remote: &remote{t: t}}
	t.page = engine.NewPage(engine.Config{
		Width: in.W, Height: in.H, DPR: in.DPR,
		Loader: loader, ScriptingEnabled: in.Scripting,
		OnFrame: func(*image.RGBA, image.Rectangle) {
			t.mu.Lock()
			t.dirty = true
			t.mu.Unlock()
			t.poke()
		},
		OnTitle:   func(s string) { t.setState(func(st *proto.State) { st.Title = s }) },
		OnURL:     func(s string) { t.setState(func(st *proto.State) { st.URL = s }) },
		OnLoading: func(b bool) { t.setState(func(st *proto.State) { st.Loading = b }) },
		OnConsole: func(string, string) {},
	})
	return nil
}

func (t *tab) poke() {
	select {
	case t.kick <- struct{}{}:
	default:
	}
}

func (t *tab) setState(f func(*proto.State)) {
	t.mu.Lock()
	f(&t.state)
	t.seq++
	b := proto.EncodeState(t.state, t.seq)
	t.mu.Unlock()
	t.mux.Notify(proto.KState, b)
}

// publish copies frames into a free slot and announces them. The page
// presents from its own copy (ReadFrame), so a frame that finds both
// slots busy is sent, merged with later ones, once the browser has
// acknowledged one.
func (t *tab) publish() {
	for {
		select {
		case <-t.kick:
		case <-t.stop:
			return
		}
		t.mu.Lock()
		p, pr, epoch, dirty := t.page, t.producer, t.epoch, t.dirty
		t.mu.Unlock()
		if p == nil || pr == nil || !dirty {
			continue
		}
		var a frames.Announce
		ok := false
		p.ReadFrame(func(img *image.RGBA, changed image.Rectangle) {
			if img != nil {
				a, ok = pr.Publish(img, changed)
			}
		})
		if !ok {
			continue // both slots busy (or no frame): an ack pokes again
		}
		t.mu.Lock()
		if t.epoch == epoch {
			t.dirty = false
		}
		t.mu.Unlock()
		if t.mux.Notify(proto.KFrame, proto.EncodeFrame(epoch, a)) != nil {
			return
		}
	}
}

// remote is the tab's network: every request goes to the browser, which
// builds it from its own record of the document (broker.Net).
type remote struct{ t *tab }

func (n *remote) Fetch(ctx context.Context, req *netload.Request) (*netload.Response, error) {
	resp, s, err := n.FetchStream(ctx, req)
	if err != nil || s == nil {
		return resp, err
	}
	defer s.Close()
	rest, err := s.ReadAll()
	if err != nil {
		return nil, err
	}
	resp.Body = append(resp.Body, rest...)
	return resp, nil
}

func (n *remote) FetchStream(ctx context.Context, req *netload.Request) (*netload.Response, *netload.Stream, error) {
	if req.URL == nil {
		return nil, nil, broker.ErrDenied
	}
	q := broker.NetRequest{
		Client: broker.DocID(netload.ClientFrom(ctx)), URL: req.URL.String(), Method: req.Method,
		Header: req.Header, Body: req.Body, Dest: req.Dest, Redirect: req.Redirect,
		Mode: "no-cors", Credentials: credentials(req.Credentials),
	}
	switch req.Dest {
	case netload.DestDocument:
		q.Mode = "navigate"
		n.t.mu.Lock()
		if req.Initiator == nil {
			// The browser's navigation: its token is for this exact URL
			// (a navigation cancelled by a newer one must not take the
			// newer one's token).
			q.Client = 0
			for i, nt := range n.t.navTokens {
				if nt.url == q.URL {
					q.NavToken = nt.tok
					n.t.navTokens = append(n.t.navTokens[:i], n.t.navTokens[i+1:]...)
					break
				}
			}
		} else if q.Client == 0 {
			// Started by the page: the browser builds it with the
			// starting document's authority. Without the document's ID
			// in the context, the current top-level document.
			q.Client = broker.DocID(n.t.top)
		}
		n.t.mu.Unlock()
	case netload.DestIframe:
		q.Mode, q.FrameParent = "navigate", q.Client
	}
	payload := proto.EncodeRequest(q)
	if payload == nil {
		return nil, nil, broker.ErrDenied
	}
	ctx, cancel := context.WithCancel(ctx)
	_, body, err := n.t.mux.CallStream(ctx, proto.KFetch, payload)
	if err != nil {
		cancel()
		return nil, nil, err
	}
	if body == nil {
		cancel()
		return nil, nil, errors.New("tab: fetch without a response")
	}
	var h [4]byte
	if _, err := io.ReadFull(body, h[:]); err != nil {
		body.Close()
		cancel()
		return nil, nil, err
	}
	hl := binary.LittleEndian.Uint32(h[:])
	if hl > proto.MaxHeadBytes {
		body.Close()
		cancel()
		return nil, nil, proto.ErrBad
	}
	hb := make([]byte, hl)
	if _, err := io.ReadFull(body, hb); err != nil {
		body.Close()
		cancel()
		return nil, nil, err
	}
	resp, complete, err := proto.DecodeHead(hb)
	if err != nil {
		body.Close()
		cancel()
		return nil, nil, err
	}
	if req.Dest == netload.DestDocument && resp.Client != 0 {
		n.t.mu.Lock()
		n.t.top = resp.Client
		n.t.mu.Unlock()
	}
	limit := req.MaxBodySize
	if limit <= 0 {
		limit = netload.DefaultMaxBodySize
	}
	s := netload.NewRemoteStream(body, limit, cancel)
	if !complete {
		return resp, s, nil
	}
	defer s.Close()
	all, err := s.ReadAll()
	if err != nil {
		return nil, nil, err
	}
	resp.Body = all
	return resp, nil, nil
}

func credentials(c netload.CredentialsMode) string {
	switch c {
	case netload.CredentialsOmit:
		return "omit"
	case netload.CredentialsSameOrigin:
		return "same-origin"
	}
	return "include"
}
