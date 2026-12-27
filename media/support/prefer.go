package support

import (
	"math"
	"os"
	"runtime"
	"slices"
	"sync/atomic"

	"browser/media"
	"browser/media/codec/video"
	"browser/media/codec/video/hw"
)

// Hardware codec preference (MSE format steering).
//
// VP9 and AV1 are decoded by our pure-Go decoders: ~3 cores for YouTube's
// AV1 720p60, more than the frame budget at 1080p60. H.264 goes to the
// GPU (VA-API, Media Foundation, VideoToolbox) at a few percent of one
// core. Sites that offer several codecs (YouTube, Vimeo, dash.js/shaka
// players) pick the most efficient one MediaSource.isTypeSupported admits,
// and YouTube ignores MediaCapabilities' smooth/powerEfficient answers for
// that choice (checked against Chromium: only isTypeSupported moves it to
// avc1). So, like Safari, which only exposes VP9/AV1 to MSE where the
// hardware decodes them, MSE does not offer a software-only VP9/AV1 when
// an OS or hardware H.264 decoder is available. Progressive playback
// (canPlayType, <video src>) is unaffected. Without an H.264 decoder
// (Linux without VA-API, -tags novaapi) nothing changes.

// preferHW: 0 = default (on), 1 = on, 2 = off.
var preferHW atomic.Int32

func init() {
	// BROWSER_PREFER_HW_CODECS=0 turns the preference off (comparisons
	// with Chromium, users who want VP9/AV1 anyway)
	if os.Getenv("BROWSER_PREFER_HW_CODECS") == "0" {
		preferHW.Store(2)
	}
}

// SetPreferHardwareCodecs turns the hardware codec preference on or off
// (on by default; a browser setting or test harness may turn it off).
func SetPreferHardwareCodecs(on bool) {
	if on {
		preferHW.Store(1)
	} else {
		preferHW.Store(2)
	}
}

// PreferHardwareCodecs reports whether the preference is on.
func PreferHardwareCodecs() bool { return preferHW.Load() != 2 }

// hwDecodes reports whether a hardware or OS decoder (not a pure-Go one)
// serves codec. Only asked once an OS H.264 decoder is registered, i.e.
// after the backends' probes answered, so hw.Capabilities does not wait.
func hwDecodes(codec string) bool {
	for _, c := range hwCapabilities() {
		if c.Codec == codec && !c.Encode && efficientAccel(c.Accel) {
			return true
		}
	}
	return false
}

// hwCapabilities lists the platform codecs (a variable for tests).
var hwCapabilities = hw.Capabilities

// mobileOS: phone and tablet CPUs. There the OS's software video
// decoders (Android's c2.android.*, Apple's software codecs) cannot keep
// up with streaming video: on a Snapdragon 765G, YouTube's software AV1
// stalls while the hardware VP9 and H.264 decoders play at 30 fps. So
// on phones only a hardware decoder counts as efficient, and MSE steers
// pages away from a codec that only a software decoder handles. Desktop
// OS software decoders (Media Foundation, VideoToolbox software) are
// fast enough and keep counting. A variable for tests.
var mobileOS = runtime.GOOS == "android" || runtime.GOOS == "ios"

// efficientAccel reports whether a decoder of this kind counts as a
// hardware/OS decoder for the MSE preference and powerEfficient.
func efficientAccel(a hw.Accel) bool {
	switch a {
	case hw.AccelHardware:
		return true
	case hw.AccelSoftware:
		return !mobileOS
	}
	return false
}

// HardwareDecodes reports whether codec (canonical name) has a hardware
// or OS decoder: MediaCapabilities' powerEfficient.
func HardwareDecodes(codec string) bool {
	switch codec {
	case media.CodecH264, media.CodecHEVC:
		// registered only by the hardware/OS backends (no Go decoder)
		return video.Supported(codec)
	case media.CodecVP8, media.CodecVP9, media.CodecAV1:
		return video.Supported(codec) && hwDecodes(codec)
	}
	return false
}

// mseHidden reports whether MSE hides codec in favour of the hardware
// H.264 decoder (see the comment at the top of this file).
func mseHidden(codec string) bool {
	if codec != media.CodecVP9 && codec != media.CodecAV1 {
		return false
	}
	if !PreferHardwareCodecs() || !h264Available() {
		return false
	}
	return !hwDecodes(codec)
}

// h264Available reports whether an H.264 decoder is registered (only the
// hardware/OS backends register one). A variable for tests.
var h264Available = func() bool { return video.Supported(media.CodecH264) }

// cpuShare scales the software decode rates measured on 16 hardware
// threads to this machine (a 4-thread laptop decodes about a quarter as
// fast while the page, YUV conversion and painting share the cores).
func cpuShare() float64 {
	n := runtime.NumCPU()
	if n >= 16 {
		return 1
	}
	if n < 2 {
		n = 2
	}
	return float64(n) / 16
}

// IsTypeAdvertised implements the static MediaSource.isTypeSupported
// probe: IsTypeSupported, false for the codecs mseHidden steers pages
// away from. addSourceBuffer and changeType still accept them
// (IsTypeSupported), so a page that appends VP9 or AV1 without asking
// first (or a hidden codec forced by a site) plays as before.
func IsTypeAdvertised(t string) bool {
	if !IsTypeSupported(t) {
		return false
	}
	_, codecs, _, _ := ParseType(t)
	for _, e := range codecs {
		if canon, ok := CanonicalCodec(e); ok && (mseHidden(canon) || mseHiddenEntry(canon, e)) {
			return false // software VP9/AV1 while H.264 has a hardware decoder
		}
	}
	return true
}

// mseHiddenEntry is mseHidden for one codecs-parameter entry: where the
// hardware decodes only some profiles (VA-API VP9 profile 0 but not 2,
// AV1 main but not high), an entry naming another profile or bit depth
// decodes in software and is hidden like a software-only codec.
func mseHiddenEntry(canon, entry string) bool {
	if canon != media.CodecVP9 && canon != media.CodecAV1 {
		return false
	}
	if !PreferHardwareCodecs() || !h264Available() {
		return false
	}
	cs, ok := video.ParseCodecString(entry)
	if !ok {
		return false
	}
	for _, c := range hwCapabilities() {
		if c.Codec != canon || c.Encode || !efficientAccel(c.Accel) {
			continue
		}
		if cs.Profile >= 0 && c.Profiles != nil && !slices.Contains(c.Profiles, cs.Profile) {
			continue
		}
		if cs.BitDepth > 8 && !slices.Contains(c.BitDepths, cs.BitDepth) {
			continue
		}
		return false
	}
	return true
}

// PlatformSizeExcluded reports whether every known platform decoder for
// codec excludes the requested size. Unknown sizes and probes do not veto.
func PlatformSizeExcluded(codec string, width, height float64) bool {
	if !(width > 0 && height > 0) {
		return false
	}
	if width > media.MaxVideoWidth || height > media.MaxVideoHeight {
		return true
	}
	return hw.PlatformSizeExcluded(codec, int(math.Ceil(width)), int(math.Ceil(height)))
}
