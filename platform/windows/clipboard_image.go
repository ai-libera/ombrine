package windows

import (
	"encoding/binary"
	"errors"

	"browser/imagecodec"
)

const (
	// maxClipboardImageBytes caps a PNG payload written by WriteClipboardImage.
	maxClipboardImageBytes = 64 << 20
	// maxClipboardDIBPixels caps the decoded CF_DIB bitmap (16M pixels = 64 MiB).
	maxClipboardDIBPixels = 16 << 20
	maxClipboardDIBSide   = 8192

	cfDIB = 8
)

func validateClipboardImage(png []byte) error {
	if len(png) == 0 || len(png) > maxClipboardImageBytes {
		return errors.New("windows: clipboard image empty or too large")
	}
	return nil
}

// encodeClipboardDIB decodes a PNG payload into a CF_DIB buffer
// (40-byte BITMAPINFOHEADER followed by bottom-up 32-bit BGRA pixels)
// so Win32 apps that do not read the registered "PNG" clipboard format
// can still paste the image.
func encodeClipboardDIB(png []byte) ([]byte, error) {
	if err := validateClipboardImage(png); err != nil {
		return nil, err
	}
	img, format, err := imagecodec.DecodeBytes(png, imagecodec.Options{
		Limits: imagecodec.Limits{
			MaxWidth:      maxClipboardDIBSide,
			MaxHeight:     maxClipboardDIBSide,
			MaxPixels:     maxClipboardDIBPixels,
			MaxInputBytes: maxClipboardImageBytes,
		},
	})
	if err != nil {
		return nil, err
	}
	if format != imagecodec.FormatPNG {
		return nil, errors.New("windows: clipboard image is not PNG")
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 || w > maxClipboardDIBSide || h > maxClipboardDIBSide || int64(w)*int64(h) > maxClipboardDIBPixels {
		return nil, errors.New("windows: clipboard image dimensions out of range")
	}
	pixSize := w * h * 4
	out := make([]byte, 40+pixSize)
	// BITMAPINFOHEADER (40 bytes, BI_RGB, positive biHeight = bottom-up).
	binary.LittleEndian.PutUint32(out[0:], 40)
	binary.LittleEndian.PutUint32(out[4:], uint32(w))
	binary.LittleEndian.PutUint32(out[8:], uint32(h))
	binary.LittleEndian.PutUint16(out[12:], 1)  // biPlanes
	binary.LittleEndian.PutUint16(out[14:], 32) // biBitCount
	binary.LittleEndian.PutUint32(out[16:], 0)  // BI_RGB
	binary.LittleEndian.PutUint32(out[20:], uint32(pixSize))
	dst := out[40:]
	for y := 0; y < h; y++ {
		sy := b.Min.Y + (h - 1 - y) // bottom-up row order
		row := y * w * 4
		for x := 0; x < w; x++ {
			r, g, bl, a := img.At(b.Min.X+x, sy).RGBA()
			o := row + x*4
			if a > 0 {
				dst[o+0] = uint8(min(255, uint64(bl)*255/uint64(a)))
				dst[o+1] = uint8(min(255, uint64(g)*255/uint64(a)))
				dst[o+2] = uint8(min(255, uint64(r)*255/uint64(a)))
			}
			dst[o+3] = uint8(a >> 8)
		}
	}
	return out, nil
}
