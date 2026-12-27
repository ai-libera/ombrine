package ui

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime/pprof"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"browser/engine"
	"browser/platform"
	"browser/platform/headless"
	"browser/profile"
)

// mobileScrollWin emulates the Android shell transport (double-buffered shared
// memory + Unix socket FRAME/ACK + shell-side surface copy) behind a phone
// TouchEventer window so end-to-end touch-scroll profiling measures the full
// path: touch input -> ui -> engine -> ui.render -> Present -> shm -> socket ->
// shell present -> ACK.
type mobileScrollWin struct {
	*headless.Window
	scale float64
	ev    chan platform.Event

	// simulated Android double-buffered shm + Unix socketpair
	bw, bh int
	stride int
	shm    []byte
	pixels [2]sync.Mutex // socket I/O does not synchronize Go memory for the race detector
	damage [2]image.Rectangle
	free   chan int
	goConn *net.UnixConn
	shConn *net.UnixConn
	shDone chan struct{}
	closed atomic.Bool

	mu             sync.Mutex
	presentCalls   int
	directPresents int
	smallDirty     int // presents with dirty area < 5% of frame (e.g. scroll indicator)
	shmCopyBytes   int64
	shCopyBytes    int64
	shmCopyDurs    []time.Duration
	waitAckDurs    []time.Duration
	presentDurs    []time.Duration
	shCopyDurs     []time.Duration
	frameTimes     []time.Time
	lastInputAt    time.Time
	inputLats      []time.Duration
	dirtyFracs     []float64
}

func newMobileScrollWin(t *testing.T, w, h int, scale float64) *mobileScrollWin {
	t.Helper()
	dir := t.TempDir()
	sockPath := filepath.Join(dir, "mscroll.sock")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: sockPath, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	accCh := make(chan *net.UnixConn, 1)
	go func() {
		c, _ := ln.AcceptUnix()
		accCh <- c
	}()
	c1, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: sockPath, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	c2 := <-accCh
	if c2 == nil {
		c1.Close()
		t.Fatal("failed to accept unix socket")
	}

	stride := w * 4
	mw := &mobileScrollWin{
		Window: headless.New(w, h),
		scale:  scale,
		ev:     make(chan platform.Event, 4096),
		bw:     w,
		bh:     h,
		stride: stride,
		shm:    make([]byte, 2*h*stride),
		free:   make(chan int, 2),
		goConn: c1,
		shConn: c2,
		shDone: make(chan struct{}),
	}
	mw.damage[0] = image.Rect(0, 0, w, h)
	mw.damage[1] = image.Rect(0, 0, w, h)
	mw.free <- 0
	mw.free <- 1

	go mw.shellLoop()
	go mw.ackLoop()
	return mw
}

func (mw *mobileScrollWin) Events() <-chan platform.Event { return mw.ev }
func (mw *mobileScrollWin) ScaleFactor() float64          { return mw.scale }
func (mw *mobileScrollWin) SetTouchEvents(bool)           {}
func (mw *mobileScrollWin) ScreenInfo() (platform.ScreenInfo, bool) {
	r := image.Rect(0, 0, mw.bw, mw.bh)
	return platform.ScreenInfo{Monitor: r, Work: r, Frame: r}, true
}

func (mw *mobileScrollWin) Close() error {
	if mw.closed.CompareAndSwap(false, true) {
		mw.goConn.Close()
		mw.shConn.Close()
		<-mw.shDone
	}
	return mw.Window.Close()
}

func (mw *mobileScrollWin) inject(e platform.Event) {
	mw.mu.Lock()
	if _, ok := e.(platform.TouchEvent); ok {
		mw.lastInputAt = time.Now()
	}
	mw.mu.Unlock()
	mw.ev <- e
}

func (mw *mobileScrollWin) resetStats() {
	mw.mu.Lock()
	mw.presentCalls = 0
	mw.directPresents = 0
	mw.smallDirty = 0
	mw.shmCopyBytes = 0
	mw.shCopyBytes = 0
	mw.shmCopyDurs = mw.shmCopyDurs[:0]
	mw.waitAckDurs = mw.waitAckDurs[:0]
	mw.presentDurs = mw.presentDurs[:0]
	mw.shCopyDurs = mw.shCopyDurs[:0]
	mw.frameTimes = mw.frameTimes[:0]
	mw.inputLats = mw.inputLats[:0]
	mw.dirtyFracs = mw.dirtyFracs[:0]
	mw.lastInputAt = time.Time{}
	mw.mu.Unlock()
}

// Present mirrors platform/android/window.go: tracks per-buffer damage, waits
// for a free buffer ACK, copies damaged rows into shm, and sends FRAME over
// the Unix socket.
func (mw *mobileScrollWin) Present(img *image.RGBA, dirty image.Rectangle) error {
	if mw.closed.Load() {
		return nil
	}
	tStart := time.Now()
	mw.mu.Lock()
	for i := range mw.damage {
		mw.damage[i] = mw.damage[i].Union(dirty)
	}
	mw.mu.Unlock()

	var bi int
	select {
	case bi = <-mw.free:
	case <-time.After(500 * time.Millisecond):
		return nil
	}
	tGotBuf := time.Now()

	mw.mu.Lock()
	r := mw.damage[bi].Intersect(img.Rect).Intersect(image.Rect(0, 0, mw.bw, mw.bh))
	mw.damage[bi] = image.Rectangle{}
	mw.mu.Unlock()

	mw.pixels[bi].Lock()
	tCopy0 := time.Now()
	base := bi * mw.bh * mw.stride
	if !r.Empty() {
		if r.Dx() == mw.bw && r.Min.X == 0 && img.Stride == mw.stride {
			so := img.PixOffset(0, r.Min.Y)
			do := base + r.Min.Y*mw.stride
			copy(mw.shm[do:do+r.Dy()*mw.stride], img.Pix[so:so+r.Dy()*img.Stride])
		} else {
			n := r.Dx() * 4
			for y := r.Min.Y; y < r.Max.Y; y++ {
				so := img.PixOffset(r.Min.X, y)
				do := base + y*mw.stride + r.Min.X*4
				copy(mw.shm[do:do+n], img.Pix[so:so+n])
			}
		}
	}
	copyDur := time.Since(tCopy0)
	mw.pixels[bi].Unlock()

	// Send 12-byte header + 32-byte FRAME payload (gen, buf, x0, y0, x1, y1, seq, reserved).
	d := dirty.Intersect(img.Rect)
	var pkt [44]byte
	binary.BigEndian.PutUint32(pkt[0:4], 103) // gFrame
	binary.BigEndian.PutUint32(pkt[8:12], 32)
	binary.BigEndian.PutUint32(pkt[12:16], 1)
	binary.BigEndian.PutUint32(pkt[16:20], uint32(bi))
	binary.BigEndian.PutUint32(pkt[20:24], uint32(int32(d.Min.X)))
	binary.BigEndian.PutUint32(pkt[24:28], uint32(int32(d.Min.Y)))
	binary.BigEndian.PutUint32(pkt[28:32], uint32(int32(d.Max.X)))
	binary.BigEndian.PutUint32(pkt[32:36], uint32(int32(d.Max.Y)))
	if _, err := mw.goConn.Write(pkt[:]); err != nil {
		return err
	}
	totalDur := time.Since(tStart)

	fullArea := float64(mw.bw * mw.bh)
	dirtyFrac := float64(d.Dx()*d.Dy()) / max(fullArea, 1)
	mw.mu.Lock()
	mw.presentCalls++
	if dirtyFrac < 0.05 {
		mw.smallDirty++
	}
	mw.shmCopyBytes += int64(r.Dx() * r.Dy() * 4)
	mw.waitAckDurs = append(mw.waitAckDurs, tGotBuf.Sub(tStart))
	mw.shmCopyDurs = append(mw.shmCopyDurs, copyDur)
	mw.presentDurs = append(mw.presentDurs, totalDur)
	mw.dirtyFracs = append(mw.dirtyFracs, dirtyFrac)
	mw.mu.Unlock()
	return nil
}

// PresentDirect mirrors platform/android/window.go PresentDirect.
func (mw *mobileScrollWin) PresentDirect(baseImg *image.RGBA, dirty image.Rectangle, paint func(dst *image.RGBA) image.Rectangle) error {
	if mw.closed.Load() {
		return nil
	}
	tStart := time.Now()
	mw.mu.Lock()
	for i := range mw.damage {
		mw.damage[i] = mw.damage[i].Union(dirty)
	}
	mw.mu.Unlock()

	var bi int
	select {
	case bi = <-mw.free:
	case <-time.After(500 * time.Millisecond):
		return nil
	}
	tGotBuf := time.Now()

	bufRect := image.Rect(0, 0, mw.bw, mw.bh)
	mw.mu.Lock()
	prior := mw.damage[bi].Intersect(bufRect)
	mw.damage[bi] = image.Rectangle{}
	mw.mu.Unlock()

	mw.pixels[bi].Lock()
	tCopy0 := time.Now()
	shmBase := bi * mw.bh * mw.stride
	var copiedBytes int64
	if baseImg != nil && !prior.Empty() {
		copyRect := func(r image.Rectangle) {
			r = r.Intersect(baseImg.Rect).Intersect(bufRect)
			if r.Empty() {
				return
			}
			copiedBytes += int64(r.Dx() * r.Dy() * 4)
			if r.Dx() == mw.bw && r.Min.X == 0 && baseImg.Stride == mw.stride {
				so := baseImg.PixOffset(0, r.Min.Y)
				do := shmBase + r.Min.Y*mw.stride
				copy(mw.shm[do:do+r.Dy()*mw.stride], baseImg.Pix[so:so+r.Dy()*baseImg.Stride])
				return
			}
			n := r.Dx() * 4
			for y := r.Min.Y; y < r.Max.Y; y++ {
				so := baseImg.PixOffset(r.Min.X, y)
				do := shmBase + y*mw.stride + r.Min.X*4
				copy(mw.shm[do:do+n], baseImg.Pix[so:so+n])
			}
		}
		if dirty.Empty() {
			copyRect(prior)
		} else {
			if prior.Min.Y < dirty.Min.Y {
				copyRect(image.Rect(prior.Min.X, prior.Min.Y, prior.Max.X, dirty.Min.Y))
			}
			if prior.Max.Y > dirty.Max.Y {
				copyRect(image.Rect(prior.Min.X, dirty.Max.Y, prior.Max.X, prior.Max.Y))
			}
			midY0, midY1 := max(prior.Min.Y, dirty.Min.Y), min(prior.Max.Y, dirty.Max.Y)
			if midY0 < midY1 {
				if prior.Min.X < dirty.Min.X {
					copyRect(image.Rect(prior.Min.X, midY0, dirty.Min.X, midY1))
				}
				if prior.Max.X > dirty.Max.X {
					copyRect(image.Rect(dirty.Max.X, midY0, prior.Max.X, midY1))
				}
			}
		}
	}
	dst := &image.RGBA{
		Pix:    mw.shm[shmBase : shmBase+mw.bh*mw.stride],
		Stride: mw.stride,
		Rect:   bufRect,
	}
	written := paint(dst).Intersect(bufRect)
	if written.Empty() {
		mw.pixels[bi].Unlock()
		mw.mu.Lock()
		mw.damage[bi] = prior
		mw.mu.Unlock()
		mw.free <- bi
		return nil
	}
	copiedBytes += int64(written.Dx() * written.Dy() * 4)
	copyDur := time.Since(tCopy0)
	mw.pixels[bi].Unlock()

	var pkt [44]byte
	binary.BigEndian.PutUint32(pkt[0:4], 103) // gFrame
	binary.BigEndian.PutUint32(pkt[8:12], 32)
	binary.BigEndian.PutUint32(pkt[12:16], 1)
	binary.BigEndian.PutUint32(pkt[16:20], uint32(bi))
	binary.BigEndian.PutUint32(pkt[20:24], uint32(int32(written.Min.X)))
	binary.BigEndian.PutUint32(pkt[24:28], uint32(int32(written.Min.Y)))
	binary.BigEndian.PutUint32(pkt[28:32], uint32(int32(written.Max.X)))
	binary.BigEndian.PutUint32(pkt[32:36], uint32(int32(written.Max.Y)))
	if _, err := mw.goConn.Write(pkt[:]); err != nil {
		return err
	}
	totalDur := time.Since(tStart)

	fullArea := float64(mw.bw * mw.bh)
	dirtyFrac := float64(written.Dx()*written.Dy()) / max(fullArea, 1)
	mw.mu.Lock()
	mw.presentCalls++
	mw.directPresents++
	if dirtyFrac < 0.05 {
		mw.smallDirty++
	}
	mw.shmCopyBytes += copiedBytes
	mw.waitAckDurs = append(mw.waitAckDurs, tGotBuf.Sub(tStart))
	mw.shmCopyDurs = append(mw.shmCopyDurs, copyDur)
	mw.presentDurs = append(mw.presentDurs, totalDur)
	mw.dirtyFracs = append(mw.dirtyFracs, dirtyFrac)
	mw.mu.Unlock()
	return nil
}

// shellLoop mirrors android/shell Presenter.java (API 31+): reads FRAME,
// tracks per-HardwareBuffer row damage across the 3 ImageWriter buffers,
// copies only damaged rows into the GraphicBuffer-sized destination, and
// replies with ACK.
func (mw *mobileScrollWin) shellLoop() {
	defer close(mw.shDone)
	var surfBufs [3][]byte
	var hbY0, hbY1 [3]int
	var hbInit [3]bool
	for i := range surfBufs {
		surfBufs[i] = make([]byte, mw.bh*mw.stride)
	}
	hbNext := 0
	var pkt [44]byte
	var ack [20]byte
	binary.BigEndian.PutUint32(ack[0:4], 12) // sAck
	binary.BigEndian.PutUint32(ack[8:12], 8)
	for {
		n := 0
		for n < len(pkt) {
			k, err := mw.shConn.Read(pkt[n:])
			if err != nil {
				return
			}
			n += k
		}
		gen := binary.BigEndian.Uint32(pkt[12:16])
		bi := int(binary.BigEndian.Uint32(pkt[16:20]))
		x0 := int(int32(binary.BigEndian.Uint32(pkt[20:24])))
		y0 := int(int32(binary.BigEndian.Uint32(pkt[24:28])))
		x1 := int(int32(binary.BigEndian.Uint32(pkt[28:32])))
		y1 := int(int32(binary.BigEndian.Uint32(pkt[32:36])))

		dy0 := max(0, min(y0, mw.bh))
		dy1 := max(dy0, min(y1, mw.bh))
		if dy1 <= dy0 || x1 <= x0 {
			dy0, dy1 = 0, mw.bh
		}
		for i := range hbInit {
			if !hbInit[i] {
				continue
			}
			if hbY1[i] <= hbY0[i] {
				hbY0[i], hbY1[i] = dy0, dy1
			} else {
				hbY0[i] = min(hbY0[i], dy0)
				hbY1[i] = max(hbY1[i], dy1)
			}
		}

		slot := hbNext
		hbNext = (hbNext + 1) % len(surfBufs)
		cy0, cy1 := 0, mw.bh
		if hbInit[slot] {
			cy0, cy1 = hbY0[slot], hbY1[slot]
			hbY0[slot], hbY1[slot] = 0, 0
		} else {
			hbInit[slot] = true
			hbY0[slot], hbY1[slot] = 0, 0
		}

		base := bi * mw.bh * mw.stride
		copyBytes := (cy1 - cy0) * mw.stride

		t0 := time.Now()
		if copyBytes > 0 {
			mw.pixels[bi].Lock()
			off := cy0 * mw.stride
			copy(surfBufs[slot][off:off+copyBytes], mw.shm[base+off:base+off+copyBytes])
			mw.pixels[bi].Unlock()
		}
		shDur := time.Since(t0)
		now := time.Now()

		mw.mu.Lock()
		mw.shCopyBytes += int64(copyBytes)
		mw.shCopyDurs = append(mw.shCopyDurs, shDur)
		mw.frameTimes = append(mw.frameTimes, now)
		if !mw.lastInputAt.IsZero() {
			mw.inputLats = append(mw.inputLats, now.Sub(mw.lastInputAt))
			mw.lastInputAt = time.Time{}
		}
		mw.mu.Unlock()

		binary.BigEndian.PutUint32(ack[12:16], gen)
		binary.BigEndian.PutUint32(ack[16:20], uint32(bi))
		if _, err := mw.shConn.Write(ack[:]); err != nil {
			return
		}
	}
}

func (mw *mobileScrollWin) ackLoop() {
	var ack [20]byte
	for {
		n := 0
		for n < len(ack) {
			k, err := mw.goConn.Read(ack[n:])
			if err != nil {
				return
			}
			n += k
		}
		bi := int(binary.BigEndian.Uint32(ack[16:20]))
		if bi >= 0 && bi < 2 {
			select {
			case mw.free <- bi:
			default:
			}
		}
	}
}

func makeArticleHTML() string {
	var b strings.Builder
	b.WriteString(`<!doctype html><html><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>Long Article</title><style>
*{box-sizing:border-box}
body{margin:0;font:16px/1.6 sans-serif;color:#1e242b;background:#fcfbf8}
header{position:sticky;top:0;z-index:10;background:#102b40;color:#fff;padding:12px 16px;display:flex;justify-content:space-between;align-items:center}
header h1{margin:0;font-size:17px}
main{padding:12px 16px 64px;max-width:680px;margin:0 auto}
h2{margin:24px 0 8px;font-size:20px;color:#102b40;border-bottom:1px solid #e2e6ea;padding-bottom:4px}
p{margin:0 0 12px}
blockquote{margin:12px 0;padding:10px 14px;border-left:4px solid #2b6cb0;background:#f0f4f8;color:#334}
code{background:#eef1f5;padding:1px 4px;border-radius:3px;font-size:14px}
.meta{color:#5f6b7a;font-size:13px;margin-bottom:16px}
</style></head><body><header><h1>The Engineering Dispatch</h1><span>Read 18 min</span></header><main>
<div class="meta">Published Dec 2026 · Mobile Rendering &amp; Input Architecture</div>`)
	for sec := 1; sec <= 24; sec++ {
		fmt.Fprintf(&b, `<h2>%d. Rendering Pipelines and Frame Pacing on Mobile Devices</h2>`, sec)
		for p := 1; p <= 4; p++ {
			fmt.Fprintf(&b, `<p>Section %d paragraph %d discusses how touch input sampling, gesture recognition, compositor-thread scrolling, raster tile caches, and shared-memory presentation interact on high-DPI mobile screens. Even modest memory bandwidth overhead multiplies quickly at 1080×2280 resolution when full frames are copied repeatedly across process boundaries. See <a href="#s%d">reference %d.%d</a> and <code>tileBandDev = 256</code> for details.</p>`, sec, p, sec, sec, p)
		}
		if sec%3 == 0 {
			fmt.Fprintf(&b, `<blockquote>Note %d: Keeping pure vertical pan and fling work off the main thread prevents layout, style, and DOM event dispatch from delaying frame presentation.</blockquote>`, sec)
		}
	}
	b.WriteString(`</main></body></html>`)
	return b.String()
}

func makeProductImages(n int) [][]byte {
	out := make([][]byte, n)
	for i := 0; i < n; i++ {
		img := image.NewRGBA(image.Rect(0, 0, 240, 240))
		r0 := uint8(40 + (i*53)%180)
		g0 := uint8(50 + (i*97)%170)
		b0 := uint8(60 + (i*131)%160)
		for y := 0; y < 240; y++ {
			for x := 0; x < 240; x++ {
				dx, dy := x-120, y-120
				if dx*dx+dy*dy < 70*70 {
					img.SetRGBA(x, y, color.RGBA{uint8((int(r0) + x/2) % 255), uint8((int(g0) + y/2) % 255), b0, 255})
				} else {
					img.SetRGBA(x, y, color.RGBA{242, 244, 247, 255})
				}
			}
		}
		var buf bytes.Buffer
		if i%3 == 0 {
			_ = png.Encode(&buf, img)
		} else {
			_ = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80})
		}
		out[i] = buf.Bytes()
	}
	return out
}

func makeShoppingHTML(nProducts int) string {
	var b strings.Builder
	b.WriteString(`<!doctype html><html><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>Shop Search</title><style>
*{box-sizing:border-box}
body{margin:0;font:14px/1.35 sans-serif;background:#eaeded;color:#0f1111}
.topbar{position:sticky;top:0;z-index:20;background:#131921;color:#fff;padding:10px 12px;display:flex;gap:8px;align-items:center}
.search{flex:1;background:#fff;color:#555;padding:8px 10px;border-radius:6px;font-size:14px}
.pills{display:flex;gap:8px;overflow-x:auto;padding:8px 12px;background:#232f3e;color:#fff;white-space:nowrap}
.pill{background:#37475a;padding:6px 12px;border-radius:16px;font-size:12px}
.list{padding:8px}
.card{display:flex;gap:12px;background:#fff;border:1px solid #ddd;border-radius:8px;padding:10px;margin-bottom:8px}
.thumb{width:120px;height:120px;flex:0 0 120px;background:#f7f8f8;border-radius:4px;overflow:hidden}
.thumb img{width:120px;height:120px;display:block}
.info{flex:1;min-width:0}
.title{font-weight:bold;font-size:14px;margin-bottom:4px;color:#0f1111}
.rating{color:#de7921;font-size:12px;margin-bottom:4px}
.price{font-size:18px;font-weight:bold;color:#0f1111}
.badge{display:inline-block;background:#cc0c39;color:#fff;font-size:11px;padding:2px 6px;border-radius:3px;margin-right:6px}
.ship{color:#565959;font-size:12px;margin-top:4px}
</style></head><body>
<div class="topbar"><strong>Shop</strong><div class="search">wireless headphones</div></div>
<div class="pills">`)
	for i := 0; i < 12; i++ {
		fmt.Fprintf(&b, `<span class="pill">Category %d</span>`, i+1)
	}
	b.WriteString(`</div><div class="list">`)
	for i := 0; i < nProducts; i++ {
		ext := "jpg"
		if i%3 == 0 {
			ext = "png"
		}
		fmt.Fprintf(&b, `<article class="card"><div class="thumb"><img src="/img/%d.%s" width="120" height="120" alt="Product %d"></div>`+
			`<div class="info"><div class="title">Studio Wireless Noise Cancelling Headphones Model %d with 40h Battery &amp; USB-C Fast Charge</div>`+
			`<div class="rating">★★★★☆ (%d reviews)</div>`+
			`<div><span class="badge">Deal</span><span class="price">$%d.99</span></div>`+
			`<div class="ship">FREE delivery Tomorrow · Sold by AudioDirect</div></div></article>`,
			i%24, ext, i+1, i+1, 120+i*37, 29+(i*13)%170)
	}
	b.WriteString(`</div></body></html>`)
	return b.String()
}

func fmtDurs(ds []time.Duration) string {
	if len(ds) == 0 {
		return "n=0"
	}
	v := slices.Clone(ds)
	slices.Sort(v)
	q := func(f float64) float64 {
		idx := min(len(v)-1, int(f*float64(len(v))))
		return float64(v[idx]) / float64(time.Millisecond)
	}
	var sum time.Duration
	for _, d := range v {
		sum += d
	}
	avg := float64(sum) / float64(len(v)) / float64(time.Millisecond)
	return fmt.Sprintf("n=%d avg=%.2fms p50=%.2fms p95=%.2fms max=%.2fms", len(v), avg, q(0.5), q(0.95), q(1.0))
}

func TestMobileScrollProfile(t *testing.T) {
	profDir := os.Getenv("MOBILESCROLL_PROF")
	if profDir == "" {
		t.Skip("set MOBILESCROLL_PROF=<dir> to run mobile touch-scroll profiling")
	}
	if err := os.MkdirAll(profDir, 0o755); err != nil {
		t.Fatal(err)
	}

	imgs := makeProductImages(24)
	articleHTML := makeArticleHTML()
	shopHTML := makeShoppingHTML(48)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/article":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, articleHTML)
		case r.URL.Path == "/shop":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, shopHTML)
		case strings.HasPrefix(r.URL.Path, "/img/"):
			var idx int
			var ext string
			_, _ = fmt.Sscanf(r.URL.Path, "/img/%d.%s", &idx, &ext)
			if idx >= 0 && idx < len(imgs) {
				if ext == "png" {
					w.Header().Set("Content-Type", "image/png")
				} else {
					w.Header().Set("Content-Type", "image/jpeg")
				}
				_, _ = w.Write(imgs[idx])
				return
			}
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	type scSpec struct {
		name   string
		url    string
		jitter bool // realistic finger horizontal drift vs exact dx==0
	}
	cases := []scSpec{
		{name: "article-realistic", url: srv.URL + "/article", jitter: true},
		{name: "article-pure-y", url: srv.URL + "/article", jitter: false},
		{name: "settings-realistic", url: "about:settings", jitter: true},
		{name: "settings-pure-y", url: "about:settings", jitter: false},
		{name: "shop-realistic", url: srv.URL + "/shop", jitter: true},
		{name: "shop-pure-y", url: srv.URL + "/shop", jitter: false},
	}

	const (
		phoneW     = 1080
		phoneH     = 2280
		phoneScale = 2.625 // 411x869 dp (Pixel-class phone)
	)

	for _, sc := range cases {
		t.Run(sc.name, func(t *testing.T) {
			prof := profile.OpenInMemory()
			ps := prof.Prefs()
			for _, host := range []string{"example.com", "news.example.org", "docs.example.net"} {
				ps.SetSite("https://"+host, profile.SiteSettings{JavaScript: profile.ToggleAllow})
			}
			mw := newMobileScrollWin(t, phoneW, phoneH, phoneScale)
			done := make(chan error, 1)
			started := make(chan *Browser, 1)
			go func() {
				done <- run(Config{
					Window:    mw,
					Profile:   prof,
					Home:      sc.url,
					Width:     phoneW,
					Height:    phoneH,
					Scripting: true,
					Quiet:     true,
				}, func(b *Browser) { started <- b })
			}()
			b := <-started
			callUI := func(fn func()) {
				ch := make(chan struct{})
				b.postUser(func() { fn(); close(ch) })
				<-ch
			}
			t.Cleanup(func() {
				callUI(func() { b.quit = true })
				<-done
				prof.Close()
			})

			var isPhone bool
			var pg *engine.Page
			var origin image.Point
			callUI(func() {
				isPhone = b.phoneLayout()
				pg = b.cur().page
				origin = b.pageOrigin()
			})
			if !isPhone {
				t.Fatal("expected b.phoneLayout() == true")
			}

			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if err := pg.WaitIdle(ctx); err != nil {
				t.Fatalf("WaitIdle: %v", err)
			}
			// Wait a short moment for initial prepaint + frame settle.
			time.Sleep(250 * time.Millisecond)

			mw.resetStats()
			var stats0 engine.ScrollStats
			var docH float64
			pg.Do(ctx, func(d *engine.Doc) {
				stats0 = d.ScrollStats()
				_, docH = d.Scroll()
			})
			_ = docH

			pf, err := os.Create(filepath.Join(profDir, sc.name+".cpu.pb.gz"))
			if err != nil {
				t.Fatal(err)
			}
			if err := pprof.StartCPUProfile(pf); err != nil {
				pf.Close()
				t.Fatal(err)
			}

			// Run 3 drag+fling gestures down the page, spaced so each fling runs ~600ms.
			startX := float64(origin.X + 540)
			startY := float64(origin.Y + 1700)
			var simT int64 = 100
			for g := 0; g < 3; g++ {
				cx, cy := startX, startY
				mw.inject(platform.TouchEvent{
					Phase:   platform.TouchStart,
					Time:    simT,
					Changed: 0,
					Points:  []platform.TouchPoint{{ID: g + 1, X: cx, Y: cy, Pressure: 1}},
				})
				time.Sleep(16 * time.Millisecond)
				for step := 1; step <= 18; step++ {
					simT += 16
					// Realistic thumb drag: ~45 px vertical per 16ms (~2800 px/s) + subtle float32 horizontal drift.
					if sc.jitter {
						cx = float64(float32(startX + math.Sin(float64(step)*0.7)*4.5 + float64(step)*0.45))
						cy = float64(float32(startY - float64(step)*45.3))
					} else {
						cy = startY - float64(step)*45.0
					}
					mw.inject(platform.TouchEvent{
						Phase:   platform.TouchMove,
						Time:    simT,
						Changed: -1,
						Points:  []platform.TouchPoint{{ID: g + 1, X: cx, Y: cy, Pressure: 1}},
					})
					time.Sleep(16 * time.Millisecond)
				}
				simT += 12
				if sc.jitter {
					cy = float64(float32(cy - 42.7))
					cx = float64(float32(cx + 0.6))
				} else {
					cy -= 42.0
				}
				mw.inject(platform.TouchEvent{
					Phase:   platform.TouchEnd,
					Time:    simT,
					Changed: 0,
					Points:  []platform.TouchPoint{{ID: g + 1, X: cx, Y: cy, Pressure: 0}},
				})
				time.Sleep(650 * time.Millisecond)
				simT += 650
			}

			pprof.StopCPUProfile()
			pf.Close()

			var stats1 engine.ScrollStats
			var endX, endY float64
			pg.Do(ctx, func(d *engine.Doc) {
				stats1 = d.ScrollStats()
				endX, endY = d.Scroll()
			})

			mw.mu.Lock()
			pCalls := mw.presentCalls
			dCalls := mw.directPresents
			smallD := mw.smallDirty
			shmB := mw.shmCopyBytes
			shB := mw.shCopyBytes
			waitD := slices.Clone(mw.waitAckDurs)
			shmD := slices.Clone(mw.shmCopyDurs)
			presD := slices.Clone(mw.presentDurs)
			shD := slices.Clone(mw.shCopyDurs)
			inLat := slices.Clone(mw.inputLats)
			fTimes := slices.Clone(mw.frameTimes)
			dFracs := slices.Clone(mw.dirtyFracs)
			mw.mu.Unlock()

			var gaps []time.Duration
			for i := 1; i < len(fTimes); i++ {
				d := fTimes[i].Sub(fTimes[i-1])
				if d < 200*time.Millisecond {
					gaps = append(gaps, d)
				}
			}
			avgDirty := 0.0
			for _, f := range dFracs {
				avgDirty += f
			}
			if len(dFracs) > 0 {
				avgDirty /= float64(len(dFracs))
			}

			t.Logf("=== %s ===", sc.name)
			t.Logf("  scrollEnd=(%.1f, %.1f) presents=%d (direct=%d smallDirty<5%%=%d) avgDirtyFrac=%.3f shmMB=%.1f shellMB=%.1f",
				endX, endY, pCalls, dCalls, smallD, avgDirty, float64(shmB)/(1<<20), float64(shB)/(1<<20))
			t.Logf("  presentTotal: %s", fmtDurs(presD))
			t.Logf("  presentShmCp: %s", fmtDurs(shmD))
			t.Logf("  presentWait:  %s", fmtDurs(waitD))
			t.Logf("  shellCopy:    %s", fmtDurs(shD))
			t.Logf("  input->shell: %s", fmtDurs(inLat))
			t.Logf("  frameGaps:    %s", fmtDurs(gaps))
			t.Logf("  engineDelta:  tiled=%d direct=%d compScrolls=%d compFrames=%d loopScrolls=%d drops=%d flingSteps=%d checkerRows=%d lowRows=%d",
				stats1.TiledFrames-stats0.TiledFrames,
				stats1.DirectFrames-stats0.DirectFrames,
				stats1.CompositorScrolls-stats0.CompositorScrolls,
				stats1.CompositorFrames-stats0.CompositorFrames,
				stats1.LoopScrolls-stats0.LoopScrolls,
				stats1.Drops-stats0.Drops,
				stats1.FlingSteps-stats0.FlingSteps,
				stats1.CheckerRows-stats0.CheckerRows,
				stats1.LowRows-stats0.LowRows)
			t.Logf("  touchDeclined=%v fallback=%v commits=%v", stats1.TouchDeclined, stats1.Fallback, stats1.Commits)
		})
	}
}
