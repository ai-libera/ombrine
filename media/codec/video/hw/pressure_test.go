package hw_test

import (
	"errors"
	"testing"

	"browser/media"
	"browser/media/codec/video"
	"browser/media/codec/video/hw"
	"browser/media/codec/video/vp9"
)

type pressureBackend struct{ vp9Backend }
type pressureDecoder struct{ vp9FakeDec }

func (b *pressureBackend) NewDecoder(hw.Capability, hw.DecoderConfig) (hw.Decoder, error) {
	b.opened++
	return &pressureDecoder{vp9FakeDec{&b.vp9Backend}}, nil
}

func (d *pressureDecoder) Decode(au *hw.AccessUnit) ([]*video.Frame, error) {
	// Backgrounded at open, then reclaimed after the first decoded key.
	if d.b.calls == 0 || d.b.calls == 2 {
		d.b.calls++
		return nil, video.ErrNeedKeyFrame
	}
	return d.vp9FakeDec.Decode(au)
}

func TestDecoderPressureResume(t *testing.T) {
	hw.ResetRegistry()
	defer hw.ResetRegistry()
	b := new(pressureBackend)
	hw.Register(b)
	hw.SetFallback(media.CodecVP9, func(o video.Options) video.Decoder { return vp9.New(o) })
	defer hw.SetFallback(media.CodecVP9, nil)
	samples := vp9Samples(t)
	d, err := hw.NewDecoder(media.CodecVP9, hw.DecoderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for i, index := range []int{0, 1, 0, 1, 2, 0} {
		frames, err := d.Decode(media.Sample{Data: samples[index]})
		for _, f := range frames {
			f.Release()
		}
		if i > 0 && index == 0 {
			if err != nil || len(frames) != 1 {
				t.Fatalf("key %d: %d frames, %v", i, len(frames), err)
			}
		} else if !errors.Is(err, video.ErrNeedKeyFrame) {
			t.Fatalf("sample %d: %v", i, err)
		}
	}
	if b.opened != 1 || b.calls != 4 {
		t.Fatalf("want same backend after pressure, opens=%d calls=%d", b.opened, b.calls)
	}
}

func TestPlatformSizeExcluded(t *testing.T) {
	b := setupWaiter(t)
	hw.FreezeCaps(map[string][]hw.Capability{b.Name(): {
		{Codec: media.CodecH264, Accel: hw.AccelHardware, MaxWidth: 1920, MaxHeight: 1920, MaxPixels: 1920 * 1088},
	}}, 0)
	if hw.PlatformSizeExcluded(media.CodecH264, 1080, 1920) || !hw.PlatformSizeExcluded(media.CodecH264, 1600, 1600) {
		t.Error("size decision does not follow the frozen capability")
	}
}
