//go:build linux || ios

package android

import (
	"image"
	"image/color"
	"net"
	"os"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"browser/internal/iosenv"
	"browser/platform/internal/hostsvc"
	"browser/platform/internal/ptypes"
)

// fakeShell plays the mobile shell's side of the protocol.
type fakeShell struct {
	t  *testing.T
	c  *net.UnixConn
	fr framer
}

func (s *fakeShell) send(typ uint32, p []byte) {
	if _, err := s.c.Write(encode(typ, 0, p)); err != nil {
		s.t.Fatal(err)
	}
}

// recv returns the next message of type typ, skipping LOG and others.
func (s *fakeShell) recv(typ uint32) msg {
	s.t.Helper()
	s.c.SetReadDeadline(time.Now().Add(5 * time.Second))
	buf := make([]byte, 64<<10)
	oob := make([]byte, syscall.CmsgSpace(4*MaxFDs))
	for {
		for {
			m, ok, err := s.fr.next()
			if err != nil {
				s.t.Fatal(err)
			}
			if !ok {
				break
			}
			if m.typ == typ {
				return m
			}
			closeFDs(m.fds)
		}
		n, oobn, _, _, err := s.c.ReadMsgUnix(buf, oob)
		if err != nil {
			s.t.Fatalf("waiting for message %d: %v", typ, err)
		}
		var fds []int
		if oobn > 0 {
			cms, _ := syscall.ParseSocketControlMessage(oob[:oobn])
			for i := range cms {
				f, _ := syscall.ParseUnixRights(&cms[i])
				fds = append(fds, f...)
			}
		}
		s.fr.feed(buf[:n], fds)
	}
}

func configMsg(w, h int) []byte {
	return new(enc).i32(w).i32(h).i32(320000).i32(1000).u32(0).i32(w).i32(h + 100).
		i32(0).i32(50).i32(0).i32(50).i32(0).i32(1).b
}

func nextEvent(t *testing.T, w *Window, match func(ptypes.Event) bool) ptypes.Event {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case e, ok := <-w.Events():
			if !ok {
				t.Fatal("event channel closed")
			}
			if match(e) {
				return e
			}
		case <-timeout:
			t.Fatal("event not delivered")
		}
	}
}

type iosBufDesc struct {
	addr uint64
	size uint64
}

type iosBuffersMsg struct {
	w, h, stride int
	gen          uint32
	nbuf         uint32
	totalSize    int
	bufs         []iosBufDesc
}

func parseIOSBuffers(t *testing.T, m msg) iosBuffersMsg {
	t.Helper()
	if len(m.fds) != 0 {
		t.Fatalf("iOS BUFFERS carried %d fds, want 0", len(m.fds))
	}
	d := newDec(m.p)
	out := iosBuffersMsg{
		w:         d.i32(),
		h:         d.i32(),
		stride:    d.i32(),
		gen:       d.u32(),
		nbuf:      d.u32(),
		totalSize: d.i32(),
	}
	if !d.ok || out.nbuf != numBuffers {
		t.Fatalf("bad iOS BUFFERS header: %+v ok=%v", out, d.ok)
	}
	for i := uint32(0); i < out.nbuf; i++ {
		out.bufs = append(out.bufs, iosBufDesc{addr: d.u64(), size: d.u64()})
	}
	if !d.ok || len(d.b) != 0 {
		t.Fatalf("bad iOS BUFFERS body: ok=%v trailing=%d", d.ok, len(d.b))
	}
	return out
}

func newSocketpairShell(t *testing.T) (goFD int, sh *fakeShell) {
	t.Helper()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	f := os.NewFile(uintptr(fds[0]), "shell-end")
	fc, err := net.FileConn(f)
	f.Close()
	if err != nil {
		syscall.Close(fds[1])
		t.Fatal(err)
	}
	uc, ok := fc.(*net.UnixConn)
	if !ok {
		fc.Close()
		syscall.Close(fds[1])
		t.Fatal("socketpair end is not UnixConn")
	}
	t.Cleanup(func() { uc.Close() })
	return fds[1], &fakeShell{t: t, c: uc}
}

func resetRetainedMmapForTest(t *testing.T) {
	t.Helper()
	clear := func() {
		retainedMu.Lock()
		bufs := retainedBufs
		retainedBufs = nil
		retainedGens = 0
		retainedBytes = 0
		retainedMu.Unlock()
		for _, b := range bufs {
			_ = syscall.Munmap(b)
		}
	}
	clear()
	t.Cleanup(clear)
}

func retainedMmapStats() (gens, totalBytes int) {
	retainedMu.Lock()
	defer retainedMu.Unlock()
	return retainedGens, retainedBytes
}

// TestIOSSocketpairMmapBuffers exercises the iOS transport over a
// socketpair: HELLO handshake, CONFIG, anonymous mmap BUFFERS with
// page-aligned (addr, size) pairs, pixel readback from raw addresses,
// resize keeping old buffers mapped until ACK of the new generation,
// memory warning delivery, and clean disconnect retaining remaining
// mappings without os.Exit.
func TestIOSSocketpairMmapBuffers(t *testing.T) {
	resetRetainedMmapForTest(t)
	goFD, sh := newSocketpairShell(t)
	cacheDir := t.TempDir()
	var gotLocales []string
	netChanges := 0

	winCh := make(chan *Window, 1)
	errCh := make(chan error, 1)
	go func() {
		w, err := OpenFD(goFD, OpenOptions{
			InProcess:    true,
			CacheDir:     cacheDir,
			KeyringName:  "iOS Keychain",
			InitialScale: 3.0,
			OnLocales:    func(l []string) { gotLocales = l },
			OnNetwork:    func(string, string, bool) { netChanges++ },
		})
		if err != nil {
			errCh <- err
			return
		}
		winCh <- w
	}()

	// Send HELLO (empty token, as on iOS) and expect HELLO reply.
	sh.send(sHello, new(enc).u32(ProtocolVersion).u32(26).str("").b)
	hm := sh.recv(gHello)
	hd := newDec(hm.p)
	if v := hd.u32(); v != ProtocolVersion {
		t.Fatalf("gHello version = %d, want %d", v, ProtocolVersion)
	}

	// Send initial CONFIG (32x16).
	sh.send(sConfig, configMsg(32, 16))
	var w *Window
	select {
	case err := <-errCh:
		t.Fatal(err)
	case w = <-winCh:
	case <-time.After(5 * time.Second):
		t.Fatal("OpenFD timed out waiting for CONFIG")
	}

	if h := hostsvc.Get(); h == nil || h.Keyring == nil || h.Keyring.Name() != "iOS Keychain" {
		t.Fatalf("unexpected hostsvc keyring: %+v", h)
	}

	// Receive BUFFERS gen 1.
	b1 := parseIOSBuffers(t, sh.recv(gBuffers))
	if b1.w != 32 || b1.h != 16 || b1.stride != 128 || b1.gen != 1 || b1.totalSize != 2*16*128 {
		t.Fatalf("gen 1 BUFFERS mismatch: %+v", b1)
	}
	pageMask := uint64(os.Getpagesize() - 1)
	for i, bd := range b1.bufs {
		if bd.addr == 0 || bd.size != 16*128 {
			t.Fatalf("gen 1 buf %d: bad desc %+v", i, bd)
		}
		if bd.addr&pageMask != 0 {
			t.Errorf("gen 1 buf %d addr %#x is not page-aligned", i, bd.addr)
		}
	}

	// Present a frame and verify pixels are readable directly from the mmap address.
	img := image.NewRGBA(image.Rect(0, 0, 32, 16))
	want := color.RGBA{R: 0x12, G: 0x34, B: 0x56, A: 0xff}
	img.SetRGBA(5, 3, want)
	if err := w.Present(img, img.Rect); err != nil {
		t.Fatal(err)
	}
	fm1 := sh.recv(gFrame)
	fd1 := newDec(fm1.p)
	fGen, fBuf := fd1.u32(), fd1.u32()
	if fGen != 1 || fBuf >= numBuffers {
		t.Fatalf("FRAME gen=%d buf=%d", fGen, fBuf)
	}
	// Verify BUFFERS addr matches the off-heap mmap base and read the pixel.
	mp := w.bufs.(*mmapPool)
	w.mu.Lock()
	bufSlice := mp.cur[fBuf]
	w.mu.Unlock()
	if gotAddr := uint64(uintptr(unsafe.Pointer(&bufSlice[0]))); gotAddr != b1.bufs[fBuf].addr {
		t.Fatalf("BUFFERS addr %#x != mmap base %#x", b1.bufs[fBuf].addr, gotAddr)
	}
	if uint64(len(bufSlice)) != b1.bufs[fBuf].size {
		t.Fatalf("BUFFERS size %d != mmap len %d", b1.bufs[fBuf].size, len(bufSlice))
	}
	off := 3*b1.stride + 5*4
	gotPx := color.RGBA{bufSlice[off], bufSlice[off+1], bufSlice[off+2], bufSlice[off+3]}
	if gotPx != want {
		t.Fatalf("pixel at mmap addr = %v, want %v", gotPx, want)
	}
	sh.send(sAck, new(enc).u32(fGen).u32(fBuf).b)

	// Resize to 48x24: gen 1 MUST remain retired (not yet unmapped) until gen 2 is ACKed.
	sh.send(sConfig, configMsg(48, 24))
	b2 := parseIOSBuffers(t, sh.recv(gBuffers))
	if b2.w != 48 || b2.h != 24 || b2.gen != 2 {
		t.Fatalf("gen 2 BUFFERS mismatch: %+v", b2)
	}
	nextEvent(t, w, func(e ptypes.Event) bool {
		re, ok := e.(ptypes.ResizeEvent)
		return ok && re.W == 48 && re.H == 24
	})

	w.mu.Lock()
	retiredBeforeAck := len(mp.retired)
	w.mu.Unlock()
	if retiredBeforeAck != 1 {
		t.Fatalf("retired gens before gen 2 ACK = %d, want 1", retiredBeforeAck)
	}
	// Gen 1 mapping is still readable until gen 2 ACK arrives.
	if bufSlice[off] != want.R {
		t.Fatalf("gen 1 pixel changed before gen 2 ACK")
	}

	// Present a gen 2 frame and ACK it -> gen 1 MUST now be unmapped.
	img2 := image.NewRGBA(image.Rect(0, 0, 48, 24))
	want2 := color.RGBA{R: 0xaa, G: 0xbb, B: 0xcc, A: 0xff}
	img2.SetRGBA(1, 1, want2)
	if err := w.Present(img2, img2.Rect); err != nil {
		t.Fatal(err)
	}
	fm2 := sh.recv(gFrame)
	fd2 := newDec(fm2.p)
	g2, bi2 := fd2.u32(), fd2.u32()
	if g2 != 2 {
		t.Fatalf("expected gen 2 frame, got %d", g2)
	}
	w.mu.Lock()
	buf2Slice := mp.cur[bi2]
	w.mu.Unlock()
	sh.send(sAck, new(enc).u32(g2).u32(bi2).b)

	// Wait for the ACK to be processed and gen 1 unmapped.
	deadline := time.Now().Add(2 * time.Second)
	for {
		w.mu.Lock()
		n := len(mp.retired)
		w.mu.Unlock()
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("gen 1 was not unmapped after gen 2 ACK (retired=%d)", n)
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Memory warning callback emits MemoryCritical immediately.
	NotifyMemoryWarning()
	nextEvent(t, w, func(e ptypes.Event) bool {
		me, ok := e.(ptypes.MemoryPressureEvent)
		return ok && me.Level == ptypes.MemoryCritical
	})

	// LOCALES and NETWORK route through iOS callbacks.
	sh.send(sLocales, new(enc).str("de-DE,en-US").b)
	sh.send(sNetwork, new(enc).str("").str("off").u32(1).b)

	// Close shell end -> Window closes cleanly without os.Exit and detaches
	// its pool while keeping gen 2 mapped so Swift readers cannot fault.
	sh.c.Close()
	select {
	case <-w.runDone:
	case <-time.After(5 * time.Second):
		t.Fatal("window did not shut down after socket close")
	}
	if len(gotLocales) != 2 || gotLocales[0] != "de-DE" || netChanges != 1 {
		t.Errorf("callbacks: locales=%v netChanges=%d", gotLocales, netChanges)
	}
	w.mu.Lock()
	if len(mp.cur) != 0 || len(mp.retired) != 0 {
		t.Errorf("pool not detached on close: cur=%d retired=%d", len(mp.cur), len(mp.retired))
	}
	w.mu.Unlock()
	if rGens, _ := retainedMmapStats(); rGens != 1 {
		t.Fatalf("retained gens after disconnect = %d, want 1", rGens)
	}
	off2 := 1*b2.stride + 1*4
	gotPx2 := color.RGBA{buf2Slice[off2], buf2Slice[off2+1], buf2Slice[off2+2], buf2Slice[off2+3]}
	if gotPx2 != want2 {
		t.Fatalf("gen 2 pixel after disconnect = %v, want %v", gotPx2, want2)
	}
}

// TestMmapPoolRetiredBound verifies that rapid unacknowledged resizes
// hit the bounded retired-generation cap rather than exhausting memory.
func TestMmapPoolRetiredBound(t *testing.T) {
	resetRetainedMmapForTest(t)
	goFD, sh := newSocketpairShell(t)
	c, err := dialFD(goFD)
	if err != nil {
		t.Fatal(err)
	}
	defer c.shutdown()
	// Drain writes on shell end so send never blocks.
	go func() {
		buf := make([]byte, 4096)
		for {
			if _, err := sh.c.Read(buf); err != nil {
				return
			}
		}
	}()
	p := newMmapPool()
	defer p.close()
	// First alloc + maxRetiredGens resizes succeed.
	for g := uint32(1); g <= maxRetiredGens+1; g++ {
		if err := p.alloc(c, 16, 16, 64, g); err != nil {
			t.Fatalf("alloc gen %d failed unexpectedly: %v", g, err)
		}
	}
	// Next unacknowledged resize must be rejected by the bound.
	if err := p.alloc(c, 16, 16, 64, maxRetiredGens+2); err == nil {
		t.Fatal("alloc beyond maxRetiredGens succeeded, want error")
	}
	// After ACK of the latest gen, retired generations are unmapped and alloc works again.
	p.onAck(maxRetiredGens + 1)
	if len(p.retired) != 0 {
		t.Fatalf("retired = %d after ACK, want 0", len(p.retired))
	}
	if err := p.alloc(c, 16, 16, 64, maxRetiredGens+2); err != nil {
		t.Fatalf("alloc after ACK failed: %v", err)
	}
}

// TestMmapPoolDisconnectRetainsBuffers verifies that neither a shell-initiated
// nor a Go-initiated disconnect unmaps active or unacknowledged retired
// buffers, so Swift readers (retained CGImages, queued FRAMEs, in-progress
// copies) cannot fault on unmapped memory.
func TestMmapPoolDisconnectRetainsBuffers(t *testing.T) {
	resetRetainedMmapForTest(t)

	for _, goInitiated := range []bool{false, true} {
		name := "shell-close"
		if goInitiated {
			name = "go-close"
		}
		t.Run(name, func(t *testing.T) {
			resetRetainedMmapForTest(t)
			goFD, sh := newSocketpairShell(t)

			winCh := make(chan *Window, 1)
			errCh := make(chan error, 1)
			go func() {
				w, err := OpenFD(goFD, OpenOptions{InProcess: true, CacheDir: t.TempDir()})
				if err != nil {
					errCh <- err
					return
				}
				winCh <- w
			}()

			sh.send(sHello, new(enc).u32(ProtocolVersion).u32(26).str("").b)
			sh.recv(gHello)
			sh.send(sConfig, configMsg(32, 16))

			var w *Window
			select {
			case err := <-errCh:
				t.Fatal(err)
			case w = <-winCh:
			case <-time.After(5 * time.Second):
				t.Fatal("OpenFD timed out")
			}

			b1 := parseIOSBuffers(t, sh.recv(gBuffers))
			img1 := image.NewRGBA(image.Rect(0, 0, 32, 16))
			want1 := color.RGBA{R: 0x33, G: 0x66, B: 0x99, A: 0xff}
			img1.SetRGBA(2, 1, want1)
			if err := w.Present(img1, img1.Rect); err != nil {
				t.Fatal(err)
			}
			fm1 := sh.recv(gFrame)
			fd1 := newDec(fm1.p)
			_, bi1 := fd1.u32(), fd1.u32()

			mp := w.bufs.(*mmapPool)
			w.mu.Lock()
			gen1Slice := mp.cur[bi1]
			w.mu.Unlock()

			// Resize to gen 2 without ACKing gen 2 so gen 1 stays retired.
			sh.send(sConfig, configMsg(40, 20))
			b2 := parseIOSBuffers(t, sh.recv(gBuffers))
			nextEvent(t, w, func(e ptypes.Event) bool {
				re, ok := e.(ptypes.ResizeEvent)
				return ok && re.W == 40 && re.H == 20
			})
			img2 := image.NewRGBA(image.Rect(0, 0, 40, 20))
			want2 := color.RGBA{R: 0xde, G: 0xad, B: 0xbe, A: 0xff}
			img2.SetRGBA(4, 3, want2)
			if err := w.Present(img2, img2.Rect); err != nil {
				t.Fatal(err)
			}
			// Leave the gen 2 FRAME unread/unacked when closing.
			w.mu.Lock()
			gen2Slice := mp.cur[0]
			w.mu.Unlock()

			if goInitiated {
				w.Close()
			} else {
				sh.c.Close()
			}
			select {
			case <-w.runDone:
			case <-time.After(5 * time.Second):
				t.Fatal("window did not shut down")
			}

			// Both gen 1 (retired) and gen 2 (current) MUST remain mapped and readable.
			rGens, _ := retainedMmapStats()
			if rGens != 2 {
				t.Fatalf("retained gens = %d, want 2", rGens)
			}
			off1 := 1*b1.stride + 2*4
			got1 := color.RGBA{gen1Slice[off1], gen1Slice[off1+1], gen1Slice[off1+2], gen1Slice[off1+3]}
			if got1 != want1 {
				t.Fatalf("gen 1 pixel after disconnect = %v, want %v", got1, want1)
			}
			off2 := 3*b2.stride + 4*4
			got2 := color.RGBA{gen2Slice[off2], gen2Slice[off2+1], gen2Slice[off2+2], gen2Slice[off2+3]}
			if got2 != want2 {
				t.Fatalf("gen 2 pixel after disconnect = %v, want %v", got2, want2)
			}
		})
	}
}

// TestMmapPoolReconnectBound verifies that repeated connect/disconnect cycles
// cannot grow retained mmap memory past maxRetiredGens / maxRetiredBytes.
func TestMmapPoolReconnectBound(t *testing.T) {
	resetRetainedMmapForTest(t)

	var kept [][]byte
	for i := 0; i < maxRetiredGens; i++ {
		goFD, sh := newSocketpairShell(t)
		c, err := dialFD(goFD)
		if err != nil {
			t.Fatal(err)
		}
		go func(uc *net.UnixConn) {
			buf := make([]byte, 4096)
			for {
				if _, err := uc.Read(buf); err != nil {
					return
				}
			}
		}(sh.c)
		p := newMmapPool()
		if err := p.alloc(c, 16, 16, 64, 1); err != nil {
			c.shutdown()
			t.Fatalf("reconnect %d alloc failed: %v", i, err)
		}
		p.cur[0][0] = byte(i + 1)
		kept = append(kept, p.cur[0])
		p.close()
		c.shutdown()
	}

	if rGens, _ := retainedMmapStats(); rGens != maxRetiredGens {
		t.Fatalf("retained gens = %d, want %d", rGens, maxRetiredGens)
	}
	for i, b := range kept {
		if b[0] != byte(i+1) {
			t.Fatalf("retained buf %d corrupted: got %d, want %d", i, b[0], i+1)
		}
	}

	// Next reconnect MUST be rejected by the retained-generation bound.
	goFD, sh := newSocketpairShell(t)
	c, err := dialFD(goFD)
	if err != nil {
		t.Fatal(err)
	}
	defer c.shutdown()
	go func() {
		buf := make([]byte, 4096)
		for {
			if _, err := sh.c.Read(buf); err != nil {
				return
			}
		}
	}()
	p := newMmapPool()
	defer p.close()
	if err := p.alloc(c, 16, 16, 64, 1); err == nil {
		t.Fatal("alloc beyond maxRetiredGens across reconnects succeeded, want error")
	}

	// Also verify the retained-byte cap across reconnects.
	resetRetainedMmapForTest(t)
	retainedMu.Lock()
	retainedGens = 1
	retainedBytes = maxRetiredBytes - 1024
	retainedMu.Unlock()
	if err := p.alloc(c, 16, 16, 64, 1); err == nil {
		t.Fatal("alloc beyond maxRetiredBytes across reconnects succeeded, want error")
	}
}

// TestWindowIgnoresOutOfRangeAck reproduces Finding 4c: an ACK with
// gen > w.gen or out-of-range buffer index must not prematurely unmap
// retired generations.
func TestWindowIgnoresOutOfRangeAck(t *testing.T) {
	resetRetainedMmapForTest(t)
	goFD, sh := newSocketpairShell(t)
	winCh := make(chan *Window, 1)
	errCh := make(chan error, 1)
	go func() {
		w, err := OpenFD(goFD, OpenOptions{InProcess: true, CacheDir: t.TempDir()})
		if err != nil {
			errCh <- err
			return
		}
		winCh <- w
	}()
	sh.send(sHello, new(enc).u32(ProtocolVersion).u32(26).str("").b)
	sh.recv(gHello)
	sh.send(sConfig, configMsg(32, 16))
	var w *Window
	select {
	case err := <-errCh:
		t.Fatal(err)
	case w = <-winCh:
	case <-time.After(5 * time.Second):
		t.Fatal("OpenFD timed out")
	}
	defer func() {
		sh.c.Close()
		<-w.runDone
	}()
	sh.recv(gBuffers) // gen 1

	// Resize to gen 2 so gen 1 is retired.
	sh.send(sConfig, configMsg(48, 24))
	sh.recv(gBuffers) // gen 2
	nextEvent(t, w, func(e ptypes.Event) bool {
		re, ok := e.(ptypes.ResizeEvent)
		return ok && re.W == 48 && re.H == 24
	})

	// Send out-of-range ACKs: future gen 99, negative buf, buf >= numBuffers.
	sh.send(sAck, new(enc).u32(99).u32(0).b)
	sh.send(sAck, new(enc).u32(2).i32(-1).b)
	sh.send(sAck, new(enc).u32(2).u32(numBuffers).b)
	// Synchronize with readLoop using a benign LOCALES message? Wait briefly.
	time.Sleep(50 * time.Millisecond)

	mp := w.bufs.(*mmapPool)
	w.mu.Lock()
	retired := len(mp.retired)
	w.mu.Unlock()
	if retired != 1 {
		t.Fatalf("retired gens after bogus ACKs = %d, want 1 (bogus ACK unmapped gen 1)", retired)
	}

	// Valid ACK for gen 2 must unmap gen 1.
	sh.send(sAck, new(enc).u32(2).u32(0).b)
	deadline := time.Now().Add(2 * time.Second)
	for {
		w.mu.Lock()
		n := len(mp.retired)
		w.mu.Unlock()
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("gen 1 not unmapped after valid gen 2 ACK (retired=%d)", n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestWindowRapidResizeRecoversOnAck reproduces Finding 4b: rapid resizes
// exceeding maxRetiredGens must not corrupt w.cfg or permanently wedge the
// window size; once an ACK frees retired buffers, the latest size is applied.
func TestWindowRapidResizeRecoversOnAck(t *testing.T) {
	resetRetainedMmapForTest(t)
	goFD, sh := newSocketpairShell(t)
	winCh := make(chan *Window, 1)
	errCh := make(chan error, 1)
	go func() {
		w, err := OpenFD(goFD, OpenOptions{InProcess: true, CacheDir: t.TempDir()})
		if err != nil {
			errCh <- err
			return
		}
		winCh <- w
	}()
	sh.send(sHello, new(enc).u32(ProtocolVersion).u32(26).str("").b)
	sh.recv(gHello)
	sh.send(sConfig, configMsg(32, 16))
	var w *Window
	select {
	case err := <-errCh:
		t.Fatal(err)
	case w = <-winCh:
	case <-time.After(5 * time.Second):
		t.Fatal("OpenFD timed out")
	}
	defer func() {
		sh.c.Close()
		<-w.runDone
	}()
	sh.recv(gBuffers) // gen 1

	// Fire maxRetiredGens + 3 rapid resizes without ACKing any frame.
	// The first maxRetiredGens succeed (retiring gens 1..maxRetiredGens),
	// and the remaining 3 hit the retired cap.
	finalW, finalH := 0, 0
	for i := 1; i <= maxRetiredGens+3; i++ {
		finalW, finalH = 32+i*4, 16+i*2
		sh.send(sConfig, configMsg(finalW, finalH))
	}
	// Receive the maxRetiredGens BUFFERS messages that succeeded.
	var lastGen uint32
	for i := 0; i < maxRetiredGens; i++ {
		b := parseIOSBuffers(t, sh.recv(gBuffers))
		lastGen = b.gen
	}
	// Wait briefly for the capped CONFIGs to be processed.
	time.Sleep(50 * time.Millisecond)

	// Size() must still match the allocated buffer dimensions (not wedged
	// ahead of w.bw/w.bh).
	sw, shH := w.Size()
	w.mu.Lock()
	bw, bh := w.bw, w.bh
	w.mu.Unlock()
	if sw != bw || shH != bh {
		t.Fatalf("Size() = %dx%d disagrees with allocated buffer %dx%d", sw, shH, bw, bh)
	}

	// Send an ACK for lastGen -> retired gens unmap and pending finalW x finalH
	// resize must be applied automatically.
	sh.send(sAck, new(enc).u32(lastGen).u32(0).b)
	bFinal := parseIOSBuffers(t, sh.recv(gBuffers))
	if bFinal.w != finalW || bFinal.h != finalH {
		t.Fatalf("recovered BUFFERS size = %dx%d, want %dx%d", bFinal.w, bFinal.h, finalW, finalH)
	}
	nextEvent(t, w, func(e ptypes.Event) bool {
		re, ok := e.(ptypes.ResizeEvent)
		return ok && re.W == finalW && re.H == finalH
	})
	if sw, shH := w.Size(); sw != finalW || shH != finalH {
		t.Fatalf("recovered Size() = %dx%d, want %dx%d", sw, shH, finalW, finalH)
	}
}

// TestInProcessSendSurvivesStall reproduces Finding 4d: on an in-process
// (iOS) connection, a brief stall longer than writeTimeout (e.g. app
// suspension) must not close the socketpair.
func TestInProcessSendSurvivesStall(t *testing.T) {
	resetRetainedMmapForTest(t)
	oldTimeout := writeTimeout
	writeTimeout = 40 * time.Millisecond
	t.Cleanup(func() { writeTimeout = oldTimeout })

	goFD, sh := newSocketpairShell(t)
	winCh := make(chan *Window, 1)
	errCh := make(chan error, 1)
	go func() {
		w, err := OpenFD(goFD, OpenOptions{InProcess: true, CacheDir: t.TempDir()})
		if err != nil {
			errCh <- err
			return
		}
		winCh <- w
	}()
	sh.send(sHello, new(enc).u32(ProtocolVersion).u32(26).str("").b)
	sh.recv(gHello)
	sh.send(sConfig, configMsg(32, 16))
	var w *Window
	select {
	case err := <-errCh:
		t.Fatal(err)
	case w = <-winCh:
	case <-time.After(5 * time.Second):
		t.Fatal("OpenFD timed out")
	}
	defer func() {
		sh.c.Close()
		<-w.runDone
	}()
	sh.recv(gBuffers)

	// Fill the socket send buffer by sending large LOG payloads while the
	// shell pauses reading for 120ms (> 40ms writeTimeout).
	payload := make([]byte, 32<<10)
	for i := range payload {
		payload[i] = 'a'
	}
	doneRead := make(chan struct{})
	go func() {
		time.Sleep(120 * time.Millisecond)
		buf := make([]byte, 64<<10)
		for {
			if _, err := sh.c.Read(buf); err != nil {
				close(doneRead)
				return
			}
		}
	}()
	for i := 0; i < 40; i++ {
		if !w.c.send(gLog, new(enc).str(string(payload)).b) {
			t.Fatalf("in-process send %d failed during 120ms stall (writeTimeout closed socketpair)", i)
		}
	}
	sh.c.Close()
	<-doneRead
}

// TestDialFDOwnershipOnError reproduces Finding 6: dialFD must NOT close
// the caller's fd on ANY error path (including non-AF_UNIX stream sockets
// such as AF_INET TCP sockets).
func TestDialFDOwnershipOnError(t *testing.T) {
	assertOpen := func(t *testing.T, fd int, label string) {
		t.Helper()
		var st syscall.Stat_t
		if err := syscall.Fstat(fd, &st); err != nil {
			t.Fatalf("%s: fd %d was closed by dialFD on error (fstat: %v)", label, fd, err)
		}
	}

	// 1. AF_INET SOCK_STREAM socket (passes Fstat S_IFSOCK and SO_TYPE==SOCK_STREAM,
	//    must be rejected as non-AF_UNIX without closing fd).
	tcpFD, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Skipf("cannot create AF_INET socket: %v", err)
	}
	defer syscall.Close(tcpFD)
	if _, err := dialFD(tcpFD); err == nil {
		t.Fatal("dialFD accepted AF_INET TCP socket, want error")
	}
	assertOpen(t, tcpFD, "AF_INET TCP socket")

	// 2. Pipe fd (not a socket).
	var pfd [2]int
	if err := syscall.Pipe(pfd[:]); err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(pfd[0])
	defer syscall.Close(pfd[1])
	if _, err := dialFD(pfd[0]); err == nil {
		t.Fatal("dialFD accepted pipe fd, want error")
	}
	assertOpen(t, pfd[0], "pipe fd")

	// 3. AF_UNIX SOCK_DGRAM socket (not SOCK_STREAM).
	dgramFDs, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_DGRAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(dgramFDs[0])
	defer syscall.Close(dgramFDs[1])
	if _, err := dialFD(dgramFDs[0]); err == nil {
		t.Fatal("dialFD accepted SOCK_DGRAM socket, want error")
	}
	assertOpen(t, dgramFDs[0], "AF_UNIX SOCK_DGRAM")

	// 4. Valid AF_UNIX SOCK_STREAM socketpair: dialFD succeeds and takes ownership.
	okFDs, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(okFDs[0])
	c, err := dialFD(okFDs[1])
	if err != nil {
		syscall.Close(okFDs[1])
		t.Fatalf("dialFD valid socketpair failed: %v", err)
	}
	c.shutdown()

	// 5. OpenFD takes ownership of fd uniformly, closing it on dialFD error
	//    so platform/open_ios.go neither leaks nor double-closes.
	tcpFD2, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Skipf("cannot create AF_INET socket: %v", err)
	}
	if _, err := OpenFD(tcpFD2, OpenOptions{InProcess: true}); err == nil {
		t.Fatal("OpenFD accepted AF_INET TCP socket, want error")
	}
	var st syscall.Stat_t
	if err := syscall.Fstat(tcpFD2, &st); err == nil {
		syscall.Close(tcpFD2)
		t.Fatalf("OpenFD leaked fd %d on dialFD error", tcpFD2)
	}
}

func TestIOSEmptyCommitClearsPreedit(t *testing.T) {
	defer iosenv.SetActiveForTest(true)()
	var s imeState
	s.compose(imeText{text: "に"})
	got := s.commit(imeText{})
	if len(got) != 2 || got[0] != (ptypes.CompositionEvent{Kind: ptypes.CompositionUpdate}) ||
		got[1] != (ptypes.CompositionEvent{Kind: ptypes.CompositionEnd}) {
		t.Fatalf("cancel must clear placed text before ending composition, got %#v", got)
	}
	if len(s.commit(imeText{})) != 0 {
		t.Error("duplicate cancel generated events")
	}
}
