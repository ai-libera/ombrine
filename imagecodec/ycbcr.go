package imagecodec

import (
	"image"

	"browser/imagecodec/internal/common"
	"browser/imagecodec/internal/jpeg"
)

// DecodeYCbCr decodes a YCbCr JPEG directly into planar Y, Cb and Cr
// buffers without upsampling or RGB conversion. The returned image has
// Rect starting at (0, 0) and one of the standard YCbCrSubsampleRatio
// values (4:4:4, 4:2:2, 4:2:0, 4:4:0, 4:1:1 or 4:1:0). Non-JPEG inputs
// and non-YCbCr JPEGs (grayscale, RGB, CMYK, YCCK, or unsupported
// sampling factors) return an error wrapping ErrUnsupported.
func DecodeYCbCr(data []byte, o Options) (*image.YCbCr, error) {
	return DecodeYCbCrInto(nil, data, o)
}

// DecodeYCbCrInto is DecodeYCbCr that reuses dst's Y, Cb and Cr planes
// when they and their strides cover the MCU-padded component planes,
// avoiding allocations during steady-state MJPEG capture. Otherwise a new
// *image.YCbCr is allocated and dst is left unchanged. Destination planes
// must not overlap.
func DecodeYCbCrInto(dst *image.YCbCr, data []byte, o Options) (m *image.YCbCr, err error) {
	defer guard(&err)
	o = o.Norm()
	if int64(len(data)) > o.Limits.MaxInputBytes {
		return nil, common.Errorf(ErrLimit, "input larger than %d bytes", o.Limits.MaxInputBytes)
	}
	format := Sniff(data)
	if format == "" {
		return nil, unknownFormat(data)
	}
	if format != FormatJPEG {
		return nil, common.Errorf(ErrUnsupported, "DecodeYCbCr requires JPEG, got %s", format)
	}
	return jpeg.DecodeYCbCrInto(dst, data, o)
}
