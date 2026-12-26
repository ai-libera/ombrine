package windows

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"testing"
	"time"

	"browser/platform/internal/ptypes"
)

func TestEncodeClipboardDIB(t *testing.T) {
	if err := validateClipboardImage(nil); err == nil {
		t.Fatal("nil image accepted")
	}
	if err := validateClipboardImage([]byte{}); err == nil {
		t.Fatal("empty image accepted")
	}

	// Build a 2x2 PNG with distinct top/bottom rows to verify bottom-up
	// row ordering and straight BGRA pixel conversion.
	src := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	src.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 0, B: 0, A: 255})    // top-left: red
	src.SetNRGBA(1, 0, color.NRGBA{R: 0, G: 255, B: 0, A: 255})    // top-right: green
	src.SetNRGBA(0, 1, color.NRGBA{R: 0, G: 0, B: 255, A: 255})    // bottom-left: blue
	src.SetNRGBA(1, 1, color.NRGBA{R: 200, G: 100, B: 50, A: 128}) // bottom-right: translucent
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatal(err)
	}
	dib, err := encodeClipboardDIB(buf.Bytes())
	if err != nil {
		t.Fatalf("encodeClipboardDIB: %v", err)
	}
	if len(dib) != 40+2*2*4 {
		t.Fatalf("dib length = %d, want %d", len(dib), 40+16)
	}
	if got := binary.LittleEndian.Uint32(dib[0:]); got != 40 {
		t.Errorf("biSize = %d, want 40", got)
	}
	if got := binary.LittleEndian.Uint32(dib[4:]); got != 2 {
		t.Errorf("biWidth = %d, want 2", got)
	}
	if got := binary.LittleEndian.Uint32(dib[8:]); got != 2 {
		t.Errorf("biHeight = %d, want 2", got)
	}
	if got := binary.LittleEndian.Uint16(dib[14:]); got != 32 {
		t.Errorf("biBitCount = %d, want 32", got)
	}
	pix := dib[40:]
	// Row 0 in bottom-up DIB is source row 1: (0,1)=blue, (1,1)=translucent.
	if pix[0] != 255 || pix[1] != 0 || pix[2] != 0 || pix[3] != 255 {
		t.Errorf("bottom-left BGRA = %v, want [255 0 0 255]", pix[0:4])
	}
	if absd(pix[4], 50) > 2 || absd(pix[5], 100) > 2 || absd(pix[6], 200) > 2 || pix[7] != 128 {
		t.Errorf("bottom-right BGRA = %v, want ~[50 100 200 128]", pix[4:8])
	}
	// Row 1 in bottom-up DIB is source row 0: (0,0)=red, (1,0)=green.
	if pix[8] != 0 || pix[9] != 0 || pix[10] != 255 || pix[11] != 255 {
		t.Errorf("top-left BGRA = %v, want [0 0 255 255]", pix[8:12])
	}
	if pix[12] != 0 || pix[13] != 255 || pix[14] != 0 || pix[15] != 255 {
		t.Errorf("top-right BGRA = %v, want [0 255 0 255]", pix[12:16])
	}

	// Non-PNG bytes fail cleanly without panicking.
	if _, err := encodeClipboardDIB([]byte("not a png")); err == nil {
		t.Fatal("non-PNG accepted by encodeClipboardDIB")
	}
}

func TestWASAPILowLatencyBufferPlan(t *testing.T) {
	period := 10 * time.Millisecond
	// 20 ms real-time call target must stay at ~20 ms total (was 50 ms before).
	dev20 := wasapiDevBufDuration(20 * time.Millisecond)
	ring20 := wasapiRingDuration(20*time.Millisecond, dev20, period)
	if dev20 != 10*time.Millisecond {
		t.Errorf("20ms target devBuf = %v, want 10ms", dev20)
	}
	if dev20+ring20 != 20*time.Millisecond {
		t.Errorf("20ms target total = %v (dev=%v ring=%v), want 20ms", dev20+ring20, dev20, ring20)
	}
	if mf := wasapiMinFill(20*time.Millisecond, period, 48000, 960); mf != 480 {
		t.Errorf("20ms minFill = %d frames, want 480 (10ms)", mf)
	}

	// Default 100 ms playback target stays unchanged (~100 ms total).
	dev100 := wasapiDevBufDuration(100 * time.Millisecond)
	ring100 := wasapiRingDuration(100*time.Millisecond, dev100, period)
	if dev100+ring100 != 100*time.Millisecond {
		t.Errorf("100ms target total = %v (dev=%v ring=%v), want 100ms", dev100+ring100, dev100, ring100)
	}
	if mf := wasapiMinFill(100*time.Millisecond, period, 48000, 1600); mf != 960 {
		t.Errorf("100ms minFill = %d frames, want 960 (20ms)", mf)
	}
}

func TestWheelPreciseAndCoalesce(t *testing.T) {
	for _, tc := range []struct {
		raw  int16
		want bool
	}{
		{0, false},
		{120, false},
		{-120, false},
		{240, false},
		{15, true},
		{-30, true},
		{60, true},
	} {
		if got := wheelPrecise(tc.raw); got != tc.want {
			t.Errorf("wheelPrecise(%d) = %v, want %v", tc.raw, got, tc.want)
		}
	}

	// Queue must not coalesce WheelEvents with differing Precise or Phase.
	q := newEvQueue()
	q.push(ptypes.WheelEvent{DY: 10, Precise: true, Phase: ptypes.WheelPhaseChanged})
	q.push(ptypes.WheelEvent{DY: 5, Precise: true, Phase: ptypes.WheelPhaseChanged})
	q.push(ptypes.WheelEvent{DY: 48, Precise: false, Phase: ptypes.WheelPhaseNone})
	q.push(ptypes.WheelEvent{DY: 2, Precise: true, Phase: ptypes.WheelPhaseEnded})
	q.end()
	out := make(chan ptypes.Event, 10)
	q.run(out, make(chan struct{}))
	var got []ptypes.WheelEvent
	for e := range out {
		got = append(got, e.(ptypes.WheelEvent))
	}
	if len(got) != 3 {
		t.Fatalf("got %d wheel events %+v, want 3", len(got), got)
	}
	if got[0].DY != 15 || !got[0].Precise || got[0].Phase != ptypes.WheelPhaseChanged {
		t.Errorf("event 0 = %+v", got[0])
	}
	if got[1].DY != 48 || got[1].Precise || got[1].Phase != ptypes.WheelPhaseNone {
		t.Errorf("event 1 = %+v", got[1])
	}
	if got[2].DY != 2 || !got[2].Precise || got[2].Phase != ptypes.WheelPhaseEnded {
		t.Errorf("event 2 = %+v", got[2])
	}
}
