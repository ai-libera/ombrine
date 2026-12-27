package remote

import (
	"bytes"
	"errors"
	"testing"

	"browser/media"
	"browser/media/codec/video/hw"
)

func TestIOSVideoService(t *testing.T) {
	starts := 0
	samples := make(chan []byte, 3)
	c := NewClient(Options{Channels: 1, ChannelSize: 1 << 20, ArenaSize: -1, Launch: func(n int) (Process, error) {
		starts++
		attempt := starts
		a, b := Pipe()
		p := &localProc{conn: a, shm: make([]byte, n), done: make(chan struct{})}
		go func() {
			defer close(p.done)
			defer b.Close()
			buf := make([]byte, MaxMessage)
			for {
				n, err := b.Recv(buf)
				if err != nil {
					return
				}
				h, r, err := parseHeader(buf[:n])
				if err != nil {
					return
				}
				w := newReply(h, StatusOK, "")
				switch h.Op {
				case OpProbe:
					writeProbe(w, []BackendCaps{{Name: "iosvt", Caps: []hw.Capability{{Codec: media.CodecHEVC, Accel: hw.AccelHardware, MaxWidth: 1920, MaxHeight: 1920, MaxPixels: 1920 * 1088, DecodeOrder: true}}}})
				case OpDecode:
					s := readSample(r, len(p.shm))
					if r.done() != nil {
						return
					}
					samples <- bytes.Clone(p.shm[:s.Len])
					if attempt == 1 {
						return
					}
					width := 16
					if attempt == 2 {
						width = 8192
					}
					writeFrames(w, framesReply{Frames: []frameDesc{{Width: width, Height: 16, Depth: 8}}})
				}
				if b.Send(w.b) != nil {
					return
				}
			}
		}()
		return p, nil
	}})
	defer c.Shutdown()
	be := c.Backend("iosvt")
	caps, err := be.Probe()
	if err != nil || len(caps) != 1 || !caps[0].DecodeOrder || caps[0].MaxPixels != 1920*1088 {
		t.Errorf("want Go reordering and area limit, got %v %v", caps, err)
	}
	param := [][]byte{{64, 1}, {66, 1}, {68, 1}}
	d, err := be.NewDecoder(hw.Capability{Accel: hw.AccelHardware}, hw.DecoderConfig{Codec: media.CodecHEVC, Width: 16, Height: 16, ParamSets: param})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for i := 0; i < 3; i++ {
		frames, err := d.Decode(&hw.AccessUnit{Key: true, HEVC: [][]byte{{38, 1, 2}}, Data: []byte{0, 0, 0, 1, 38, 1, 2}})
		if i < 2 && !errors.Is(err, ErrLost) {
			t.Fatalf("fault %d: %v", i, err)
		}
		if i == 2 && (err != nil || len(frames) != 1) {
			t.Fatalf("restart: %v %v", frames, err)
		}
		for _, f := range frames {
			f.Release()
		}
		want := []byte{3, 0, 0, 0, 2, 0, 0, 0, 64, 1, 2, 0, 0, 0, 66, 1, 2, 0, 0, 0, 68, 1, 0, 0, 0, 3, 38, 1, 2}
		if got := <-samples; !bytes.Equal(got, want) {
			t.Errorf("attempt %d: got %x want %x", i, got, want)
		}
	}
}
