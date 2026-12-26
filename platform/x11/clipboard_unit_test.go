package x11

import (
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"browser/platform/internal/ptypes"
)

// clipFakeServer is a minimal in-process X11 server over net.Pipe that
// supports opening a Window, tracking selection ownership, answering
// TranslateCoordinates, and injecting arbitrary events (such as stale
// SelectionClear events).
type clipFakeServer struct {
	t   *testing.T
	srv net.Conn

	mu        sync.Mutex
	seq       uint16
	atoms     map[string]uint32
	nextAtom  uint32
	selOwner  map[uint32]uint32
	clientPos [2]int16 // root-relative x, y for TranslateCoordinates
	onSetSel  func(sel, owner uint32, seq uint16)
	done      chan struct{}
}

func startClipFakeServer(t *testing.T) (*clipFakeServer, *Window) {
	t.Helper()
	cli, srv := net.Pipe()
	fs := &clipFakeServer{
		t:         t,
		srv:       srv,
		atoms:     map[string]uint32{},
		nextAtom:  200,
		selOwner:  map[uint32]uint32{},
		clientPos: [2]int16{120, 80},
		done:      make(chan struct{}),
	}
	go fs.serve()

	oldXKB := useXKBAutoRepeat
	useXKBAutoRepeat = false
	defer func() { useXKBAutoRepeat = oldXKB }()

	c, err := newConn(cli, "", nil, 0)
	if err != nil {
		srv.Close()
		t.Fatalf("newConn: %v", err)
	}
	c.logf = func(string, ...any) {}
	win, err := newWindow(c, "clip-test", 100, 80, ptypes.OpenOptions{})
	if err != nil {
		c.close()
		srv.Close()
		t.Fatalf("newWindow: %v", err)
	}
	t.Cleanup(func() {
		win.Close()
		srv.Close()
		<-fs.done
	})
	return fs, win
}

func (fs *clipFakeServer) sendEvent(ev [32]byte) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	_, _ = fs.srv.Write(ev[:])
}

func (fs *clipFakeServer) serve() {
	defer close(fs.done)
	defer fs.srv.Close()
	// Client setup handshake: 12-byte header + padded auth strings.
	var hs [12]byte
	if _, err := io.ReadFull(fs.srv, hs[:]); err != nil {
		return
	}
	nName := int(le.Uint16(hs[6:]))
	nData := int(le.Uint16(hs[8:]))
	rest := nName + pad4(nName) + nData + pad4(nData)
	if rest > 0 {
		if _, err := io.CopyN(io.Discard, fs.srv, int64(rest)); err != nil {
			return
		}
	}
	body := buildSetup()
	for len(body)%4 != 0 {
		body = append(body, 0)
	}
	reply := []byte{1, 0, 11, 0, 0, 0, 0, 0}
	le.PutUint16(reply[6:], uint16(len(body)/4))
	if _, err := fs.srv.Write(append(reply, body...)); err != nil {
		return
	}
	for {
		var hdr [4]byte
		if _, err := io.ReadFull(fs.srv, hdr[:]); err != nil {
			return
		}
		op := hdr[0]
		words := int(le.Uint16(hdr[2:]))
		var body []byte
		if words == 0 {
			var ext [4]byte
			if _, err := io.ReadFull(fs.srv, ext[:]); err != nil {
				return
			}
			words = int(le.Uint32(ext[:])) - 1
		}
		if words > 1 {
			body = make([]byte, (words-1)*4)
			if _, err := io.ReadFull(fs.srv, body); err != nil {
				return
			}
		}
		fs.mu.Lock()
		fs.seq++
		seq := fs.seq
		fs.mu.Unlock()

		switch op {
		case opInternAtom:
			n := int(le.Uint16(body[0:]))
			name := string(body[4 : 4+n])
			fs.mu.Lock()
			a := fs.atoms[name]
			if a == 0 {
				a = fs.nextAtom
				fs.nextAtom++
				fs.atoms[name] = a
			}
			var rep [32]byte
			rep[0] = 1
			le.PutUint16(rep[2:], seq)
			le.PutUint32(rep[8:], a)
			_, _ = fs.srv.Write(rep[:])
			fs.mu.Unlock()
		case opQueryExtension:
			fs.mu.Lock()
			var rep [32]byte
			rep[0] = 1
			le.PutUint16(rep[2:], seq)
			_, _ = fs.srv.Write(rep[:])
			fs.mu.Unlock()
		case opGetKeyboardMapping:
			fs.mu.Lock()
			var rep [32]byte
			rep[0] = 1
			rep[1] = 1
			le.PutUint16(rep[2:], seq)
			count := int(body[1])
			le.PutUint32(rep[4:], uint32(count))
			buf := make([]byte, 32+count*4)
			copy(buf, rep[:])
			_, _ = fs.srv.Write(buf)
			fs.mu.Unlock()
		case opGetModifierMapping:
			fs.mu.Lock()
			var rep [32]byte
			rep[0] = 1
			rep[1] = 1
			le.PutUint16(rep[2:], seq)
			le.PutUint32(rep[4:], 2)
			buf := make([]byte, 32+8)
			copy(buf, rep[:])
			_, _ = fs.srv.Write(buf)
			fs.mu.Unlock()
		case opGetProperty:
			fs.mu.Lock()
			var rep [32]byte
			rep[0] = 1
			le.PutUint16(rep[2:], seq)
			_, _ = fs.srv.Write(rep[:])
			fs.mu.Unlock()
		case opGetInputFocus:
			fs.mu.Lock()
			var rep [32]byte
			rep[0] = 1
			le.PutUint16(rep[2:], seq)
			_, _ = fs.srv.Write(rep[:])
			fs.mu.Unlock()
		case opSetSelectionOwner:
			owner := le.Uint32(body[0:])
			sel := le.Uint32(body[4:])
			fs.mu.Lock()
			fs.selOwner[sel] = owner
			cb := fs.onSetSel
			fs.mu.Unlock()
			if cb != nil {
				cb(sel, owner, seq)
			}
		case opGetSelectionOwner:
			sel := le.Uint32(body[0:])
			fs.mu.Lock()
			owner := fs.selOwner[sel]
			var rep [32]byte
			rep[0] = 1
			le.PutUint16(rep[2:], seq)
			le.PutUint32(rep[8:], owner)
			_, _ = fs.srv.Write(rep[:])
			fs.mu.Unlock()
		case capOpTranslateCoordinates:
			fs.mu.Lock()
			var rep [32]byte
			rep[0] = 1
			rep[1] = 1 // same-screen = true
			le.PutUint16(rep[2:], seq)
			le.PutUint16(rep[12:], uint16(fs.clientPos[0]))
			le.PutUint16(rep[14:], uint16(fs.clientPos[1]))
			_, _ = fs.srv.Write(rep[:])
			fs.mu.Unlock()
		}
	}
}

// TestStaleSelectionClearIgnored verifies that a SelectionClear event
// generated before our latest SetSelectionOwner (sequence < takeSeq)
// does not clear our newly acquired selection ownership, while a fresh
// SelectionClear (sequence >= takeSeq) does.
func TestStaleSelectionClearIgnored(t *testing.T) {
	fs, win := startClipFakeServer(t)

	if err := win.WriteClipboard("first"); err != nil {
		t.Fatalf("WriteClipboard first: %v", err)
	}
	var firstSeq, secondSeq uint16
	fs.mu.Lock()
	firstSeq = fs.seq
	fs.onSetSel = func(sel, owner uint32, seq uint16) {
		fs.mu.Lock()
		secondSeq = seq
		fs.mu.Unlock()
		// Inject a stale SelectionClear stamped with firstSeq (< secondSeq),
		// modeling another client's take that raced before our second take.
		var ev [32]byte
		ev[0] = evSelectionClear
		le.PutUint16(ev[2:], firstSeq)
		le.PutUint32(ev[8:], win.id)
		le.PutUint32(ev[12:], sel)
		fs.sendEvent(ev)
	}
	fs.mu.Unlock()

	if err := win.WriteClipboard("second"); err != nil {
		t.Fatalf("WriteClipboard second: %v", err)
	}
	fs.mu.Lock()
	gotSecondSeq := secondSeq
	fs.mu.Unlock()
	// Let the event goroutine process the injected SelectionClear.
	if err := win.c.sync(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)

	win.clip.mu.Lock()
	owned := win.clip.owned
	text := win.clip.text
	win.clip.mu.Unlock()
	if !owned || text != "second" {
		t.Fatalf("stale SelectionClear (seq %d < takeSeq %d) cleared ownership: owned=%v text=%q", firstSeq, gotSecondSeq, owned, text)
	}

	// Now send a fresh SelectionClear stamped with seq >= secondSeq:
	// ownership MUST be cleared.
	var fresh [32]byte
	fresh[0] = evSelectionClear
	le.PutUint16(fresh[2:], gotSecondSeq)
	le.PutUint32(fresh[8:], win.id)
	le.PutUint32(fresh[12:], win.atoms.clipboard)
	fs.sendEvent(fresh)

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		win.clip.mu.Lock()
		o := win.clip.owned
		win.clip.mu.Unlock()
		if !o {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("fresh SelectionClear (seq %d) did not clear ownership", gotSecondSeq)
}

func TestWindowDisplayNameAndScreenPosition(t *testing.T) {
	_, win := startClipFakeServer(t)
	win.display = ":42.0"
	if got := win.DisplayName(); got != ":42.0" {
		t.Fatalf("DisplayName() = %q, want %q", got, ":42.0")
	}
	if got := windowDisplay(win); got != ":42.0" {
		t.Fatalf("windowDisplay(win) = %q, want %q", got, ":42.0")
	}
	sp, ok := any(win).(interface{ ScreenPosition() (int, int, bool) })
	if !ok {
		t.Fatal("*x11.Window does not implement ScreenPositioner")
	}
	x, y, posOK := sp.ScreenPosition()
	if !posOK || x != 120 || y != 80 {
		t.Fatalf("ScreenPosition() = (%d, %d, %v), want (120, 80, true)", x, y, posOK)
	}
}

func TestWidenSeq(t *testing.T) {
	for _, tc := range []struct {
		sent  uint64
		seq16 uint16
		want  uint64
	}{
		{42, 41, 41},
		{42, 42, 42},
		{65540, 65534, 65534}, // across 16-bit wraparound
		{65540, 4, 65540},
		{100000, 55000, 55000}, // > 32768 gap
		{10, 500, 500},         // hostile future seq: no underflow
	} {
		if got := widenSeq(tc.sent, tc.seq16); got != tc.want {
			t.Errorf("widenSeq(%d, %d) = %d, want %d", tc.sent, tc.seq16, got, tc.want)
		}
	}
}
