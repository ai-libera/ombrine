package webcodecs

import (
	"testing"

	"browser/media"
	"browser/media/codec/video/hw"
)

func TestDecoderArea(t *testing.T) {
	prev := capsFn
	defer func() { capsFn = prev }()
	capsFn = func() []hw.Capability {
		return []hw.Capability{{Codec: media.CodecH264, Accel: hw.AccelHardware, MaxWidth: 1920, MaxHeight: 1920, MaxPixels: 1920 * 1088}}
	}
	vc := VideoCodec{Codec: media.CodecH264, Profile: 66, BitDepth: 8}
	for _, size := range [][2]int{{1920, 1080}, {1080, 1920}, {1440, 1440}} {
		if !VideoDecoderSupported(vc, size[0], size[1], PreferHardware) {
			t.Errorf("rejected %v", size)
		}
	}
	if VideoDecoderSupported(vc, 1600, 1600, PreferHardware) {
		t.Error("accepted oversize square")
	}
}
