// Package proto defines the messages between the browser and a tab
// process (docs/tab-isolation.md) on top of tabproc/wire. Every decoder
// treats its input as hostile: sizes and counts are bounded, and a
// message that does not decode exactly is an error.
package proto

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"browser/netload"
	"browser/platform"
	"browser/tabproc/broker"
	"browser/tabproc/frames"
	"browser/tabproc/wire"
)

// Message kinds. Calls expect a reply; notifications (Notify) do not.
const (
	// Parent to tab.
	KInit     wire.Kind = 1 + iota // call: Init; empty reply once the page exists
	KNavigate                      // notify: Navigate
	KInput                         // notify: one input event
	KResize                        // call: Resize; empty reply once the new layout is in use
	KFrameAck                      // notify: slot and generation the parent has copied
	// Tab to parent.
	KFrame // notify: frames.Announce
	KState // notify: State
	KFetch // stream call: broker.NetRequest; stream: response head, then body
	// Parent to tab (added after the first kinds: values must not move).
	KVisible // notify: one byte, 1 if the tab is shown
	KTrim    // notify: one byte, 1 to also drop decoded images: release what can be rebuilt
)

// EncodeFlag and DecodeFlag carry KVisible and KTrim.
func EncodeFlag(v bool) []byte {
	if v {
		return []byte{1}
	}
	return []byte{0}
}

func DecodeFlag(b []byte) (bool, error) {
	if len(b) != 1 || b[0] > 1 {
		return false, ErrBad
	}
	return b[0] == 1, nil
}

// ErrBad is returned for a message that does not decode.
var ErrBad = errors.New("proto: malformed message")

const (
	maxURL     = 16 << 10
	maxTitle   = 4 << 10
	maxHeaders = 128
	// MaxHeadBytes bounds an encoded response head (it must fit in one
	// wire message with room to spare). A response with larger headers
	// fails in the tab.
	MaxHeadBytes = 96 << 10
	maxBody      = 8 << 20 // request bodies (as broker.Build)
)

// Init starts the page: viewport in device pixels, scale, scripting, and
// the frame layout in the shared memory.
type Init struct {
	W, H      int
	DPR       float64
	Scripting bool
	Layout    frames.Layout
}

func validSize(w, h int, dpr float64) bool {
	return w > 0 && h > 0 && w <= 16384 && h <= 16384 && dpr >= 0.25 && dpr <= 8
}

func (m Init) Encode() []byte {
	var w wire.Writer
	w.U32(uint32(m.W))
	w.U32(uint32(m.H))
	w.F64(m.DPR)
	w.Bool(m.Scripting)
	m.Layout.Encode(&w)
	return w.Out()
}

// DecodeInit checks the layout against the shared memory size.
func DecodeInit(b []byte, shm int64) (Init, error) {
	r := wire.NewReader(b)
	m := Init{W: int(r.U32()), H: int(r.U32()), DPR: r.F64(), Scripting: r.Bool()}
	l, err := frames.DecodeLayout(r, shm)
	if err != nil || !validSize(m.W, m.H, m.DPR) || l.W != m.W || l.H != m.H {
		return Init{}, ErrBad
	}
	m.Layout = l
	return m, nil
}

// Resize changes the viewport; the layout is the new frame layout.
type Resize struct {
	W, H   int
	Layout frames.Layout
}

func (m Resize) Encode() []byte {
	var w wire.Writer
	w.U32(uint32(m.W))
	w.U32(uint32(m.H))
	m.Layout.Encode(&w)
	return w.Out()
}

func DecodeResize(b []byte, shm int64) (Resize, error) {
	r := wire.NewReader(b)
	m := Resize{W: int(r.U32()), H: int(r.U32())}
	l, err := frames.DecodeLayout(r, shm)
	if err != nil || !validSize(m.W, m.H, 1) || l.W != m.W || l.H != m.H {
		return Resize{}, ErrBad
	}
	m.Layout = l
	return m, nil
}

// Navigate loads URL as the tab's new top-level document. Token is the
// broker's one-use navigation token for exactly this URL (0 for a URL
// the tab loads without the network, such as about: or data:).
type Navigate struct {
	URL   string
	Token uint64
}

func (m Navigate) Encode() []byte {
	var w wire.Writer
	w.Str(m.URL)
	w.U64(m.Token)
	return w.Out()
}

func DecodeNavigate(b []byte) (Navigate, error) {
	r := wire.NewReader(b)
	m := Navigate{URL: r.Str(maxURL), Token: r.U64()}
	if r.Done() != nil {
		return Navigate{}, ErrBad
	}
	return m, nil
}

// FrameAck returns a frame slot to the tab.
type FrameAck struct {
	Slot int
	Gen  uint64
}

func (m FrameAck) Encode() []byte {
	var w wire.Writer
	w.U8(uint8(m.Slot))
	w.U64(m.Gen)
	return w.Out()
}

func DecodeFrameAck(b []byte) (FrameAck, error) {
	r := wire.NewReader(b)
	m := FrameAck{Slot: int(r.U8()), Gen: r.U64()}
	if r.Done() != nil || m.Slot > 1 || m.Gen == 0 {
		return FrameAck{}, ErrBad
	}
	return m, nil
}

// State is what the browser shows about the tab. The tab reports it, so
// it is a claim: the browser's own record of the document (broker.Docs)
// is the authority for the URL and the origin.
type State struct {
	Title   string
	URL     string
	Loading bool
}

// EncodeState adds a sequence number: notifications may be handled out
// of order, and the browser keeps the newest.
func EncodeState(m State, seq uint64) []byte {
	var w wire.Writer
	w.U64(seq)
	w.Str(clip(m.Title, maxTitle))
	w.Str(clip(m.URL, maxURL))
	w.Bool(m.Loading)
	return w.Out()
}

func DecodeState(b []byte) (State, uint64, error) {
	r := wire.NewReader(b)
	seq := r.U64()
	m := State{Title: r.Str(maxTitle), URL: r.Str(maxURL), Loading: r.Bool()}
	if r.Done() != nil {
		return State{}, 0, ErrBad
	}
	return m, seq, nil
}

// EncodeFrame announces a frame of the layout set by the epoch-th resize
// (0: Init's layout). A resize reply can overtake earlier frame
// notifications, which the browser then drops by their epoch.
func EncodeFrame(epoch uint32, a frames.Announce) []byte {
	var w wire.Writer
	w.U32(epoch)
	a.Encode(&w)
	return w.Out()
}

func DecodeFrame(b []byte) (uint32, frames.Announce, error) {
	r := wire.NewReader(b)
	epoch := r.U32()
	a, err := frames.DecodeAnnounce(r)
	if err != nil {
		return 0, frames.Announce{}, ErrBad
	}
	return epoch, a, nil
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for len(s) > 0 && s[len(s)-1]&0xC0 == 0x80 { // no cut UTF-8 sequence
		s = s[:len(s)-1]
	}
	if len(s) > 0 && s[len(s)-1] >= 0xC0 {
		s = s[:len(s)-1]
	}
	return s
}

// Input event kinds.
const (
	inMouse = 1 + iota
	inWheel
	inKey
)

const maxKeyText = 256

// EncodeInput encodes the input events a tab accepts (mouse, wheel,
// key); it returns nil for any other event.
func EncodeInput(ev platform.Event) []byte {
	var w wire.Writer
	switch e := ev.(type) {
	case platform.MouseEvent:
		w.U8(inMouse)
		w.I64(int64(e.X))
		w.I64(int64(e.Y))
		w.U8(uint8(e.Button))
		w.U8(uint8(e.Buttons))
		w.U32(uint32(e.Mods))
		w.U8(uint8(e.Kind))
	case platform.WheelEvent:
		w.U8(inWheel)
		w.I64(int64(e.X))
		w.I64(int64(e.Y))
		w.F64(e.DX)
		w.F64(e.DY)
		w.U8(uint8(e.DeltaMode))
		w.U32(uint32(e.Mods))
		w.Bool(e.Precise)
		w.U8(uint8(e.Phase))
	case platform.KeyEvent:
		if len(e.Key) > maxKeyText || len(e.Code) > maxKeyText || len(e.Text) > maxKeyText {
			return nil
		}
		w.U8(inKey)
		w.Str(e.Key)
		w.Str(e.Code)
		w.Str(e.Text)
		w.U32(uint32(e.Mods))
		w.Bool(e.Down)
		w.Bool(e.Repeat)
	default:
		return nil
	}
	return w.Out()
}

// DecodeInput decodes one input event; coordinates are bounded to the
// frame size limit.
func DecodeInput(b []byte) (platform.Event, error) {
	r := wire.NewReader(b)
	coord := func() int {
		v := r.I64()
		if v < -16384 || v > 32768 {
			return -1 << 20
		}
		return int(v)
	}
	var ev platform.Event
	switch r.U8() {
	case inMouse:
		e := platform.MouseEvent{X: coord(), Y: coord(), Button: int(r.U8()), Buttons: int(r.U8()), Mods: platform.Mods(r.U32()), Kind: platform.MouseKind(r.U8())}
		if e.X == -1<<20 || e.Y == -1<<20 || e.Button > platform.ButtonForward || e.Buttons > 31 || e.Kind > platform.MouseLeave {
			return nil, ErrBad
		}
		ev = e
	case inWheel:
		e := platform.WheelEvent{X: coord(), Y: coord(), DX: r.F64(), DY: r.F64(), DeltaMode: int(r.U8()), Mods: platform.Mods(r.U32()), Precise: r.Bool(), Phase: platform.WheelPhase(r.U8())}
		if e.X == -1<<20 || e.Y == -1<<20 || !(e.DX > -1e6 && e.DX < 1e6) || !(e.DY > -1e6 && e.DY < 1e6) || e.DeltaMode > platform.DeltaPage || e.Phase > platform.WheelPhaseMomentumEnded {
			return nil, ErrBad
		}
		ev = e
	case inKey:
		ev = platform.KeyEvent{Key: r.Str(maxKeyText), Code: r.Str(maxKeyText), Text: r.Str(maxKeyText), Mods: platform.Mods(r.U32()), Down: r.Bool(), Repeat: r.Bool()}
	default:
		return nil, ErrBad
	}
	if r.Done() != nil {
		return nil, ErrBad
	}
	return ev, nil
}

func encodeHeader(w *wire.Writer, h http.Header) {
	n := 0
	for _, vs := range h {
		n += len(vs)
	}
	w.U32(uint32(n))
	for k, vs := range h {
		for _, v := range vs {
			w.Str(k)
			w.Str(v)
		}
	}
}

func decodeHeader(r *wire.Reader, max int) http.Header {
	n := int(r.U32())
	if n > max {
		r.Count(-1) // poisons the reader
		return nil
	}
	h := http.Header{}
	for range n {
		k := r.Str(1024)
		v := r.Str(64 << 10)
		h[k] = append(h[k], v) // the key as sent: canonical form is the sender's business
	}
	return h
}

// EncodeRequest encodes a tab's network request.
func EncodeRequest(q broker.NetRequest) []byte {
	var w wire.Writer
	w.U64(uint64(q.Client))
	w.Str(q.URL)
	w.Str(q.Method)
	encodeHeader(&w, q.Header)
	w.Bytes(q.Body)
	w.U8(uint8(q.Dest))
	w.Str(q.Mode)
	w.Str(q.Credentials)
	w.U8(uint8(q.Redirect))
	w.U64(uint64(q.FrameParent))
	w.U64(q.NavToken)
	return w.Out()
}

// DecodeRequest decodes a tab's network request; broker.Build checks
// what it asks for.
func DecodeRequest(b []byte) (broker.NetRequest, error) {
	r := wire.NewReader(b)
	q := broker.NetRequest{Client: broker.DocID(r.U64()), URL: r.Str(maxURL), Method: r.Str(32)}
	q.Header = decodeHeader(r, maxHeaders)
	q.Body = r.Bytes(maxBody)
	q.Dest = netload.Destination(r.U8())
	q.Mode = r.Str(32)
	q.Credentials = r.Str(32)
	q.Redirect = netload.RedirectMode(r.U8())
	q.FrameParent = broker.DocID(r.U64())
	q.NavToken = r.U64()
	if r.Done() != nil {
		return broker.NetRequest{}, ErrBad
	}
	return q, nil
}

// Head is a response as the tab first sees it. The stream of a KFetch
// call carries a 4-byte little-endian head length, the encoded head,
// then the body: with Complete, the whole body (the response had no
// stream); otherwise the bytes after resp.Body, which then holds the
// first bytes (MIME and encoding sniffing, netload.FetchStream).
//
// EncodeHead returns nil if the head is over MaxHeadBytes; resp.Body is
// encoded only if !complete.
func EncodeHead(resp *netload.Response, complete bool) []byte {
	var w wire.Writer
	w.U64(resp.Client)
	urlStr := func(u *url.URL) string {
		if u == nil {
			return ""
		}
		return u.String()
	}
	w.Str(urlStr(resp.URL))
	list := resp.URLList
	if len(list) > 32 {
		list = list[len(list)-32:]
	}
	w.U32(uint32(len(list)))
	for _, u := range list {
		w.Str(urlStr(u))
	}
	w.U32(uint32(resp.Status))
	w.Str(resp.StatusText)
	encodeHeader(&w, resp.Header)
	w.Str(resp.ContentType)
	w.Str(resp.Charset)
	w.Str(resp.MIMEType.Type)
	w.Str(resp.MIMEType.Subtype)
	w.U32(uint32(len(resp.MIMEType.Params)))
	for _, p := range resp.MIMEType.Params {
		w.Str(p.Name)
		w.Str(p.Value)
	}
	w.Bool(resp.Redirected)
	w.Bool(resp.FromCache)
	w.Bool(resp.NoSniff)
	w.Str(resp.Proto)
	w.U8(uint8(resp.AddressSpace))
	w.Str(resp.Method)
	w.Str(resp.Referrer)
	w.Bool(complete)
	if complete {
		w.Bytes(nil)
	} else {
		w.Bytes(resp.Body)
	}
	b := w.Out()
	if len(b) > MaxHeadBytes {
		return nil
	}
	return b
}

// DecodeHead decodes a response head (in the tab: from the parent).
func DecodeHead(b []byte) (resp *netload.Response, complete bool, err error) {
	if len(b) > MaxHeadBytes {
		return nil, false, ErrBad
	}
	r := wire.NewReader(b)
	resp = &netload.Response{Client: r.U64()}
	parse := func(s string) *url.URL {
		if s == "" {
			return nil
		}
		u, err := url.Parse(s)
		if err != nil {
			r.Count(-1)
		}
		return u
	}
	resp.URL = parse(r.Str(maxURL))
	n := int(r.U32())
	if n > 32 {
		return nil, false, ErrBad
	}
	for range n {
		resp.URLList = append(resp.URLList, parse(r.Str(maxURL)))
	}
	resp.Status = int(r.U32())
	resp.StatusText = r.Str(256)
	resp.Header = decodeHeader(r, 1024)
	resp.ContentType = r.Str(1024)
	resp.Charset = r.Str(256)
	resp.MIMEType.Type = r.Str(256)
	resp.MIMEType.Subtype = r.Str(256)
	np := int(r.U32())
	if np > 64 {
		return nil, false, ErrBad
	}
	for range np {
		resp.MIMEType.Params = append(resp.MIMEType.Params, netload.MIMEParam{Name: r.Str(256), Value: r.Str(1024)})
	}
	resp.Redirected = r.Bool()
	resp.FromCache = r.Bool()
	resp.NoSniff = r.Bool()
	resp.Proto = r.Str(32)
	resp.AddressSpace = netload.AddressSpace(r.U8())
	resp.Method = r.Str(32)
	resp.Referrer = r.Str(maxURL)
	complete = r.Bool()
	resp.Body = r.Bytes(MaxHeadBytes)
	if r.Done() != nil || resp.URL == nil || resp.Status < 100 || resp.Status > 999 || strings.ContainsAny(resp.StatusText, "\r\n") || complete && len(resp.Body) > 0 {
		return nil, false, ErrBad
	}
	return resp, complete, nil
}
