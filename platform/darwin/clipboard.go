package darwin

import "errors"

const (
	// maxClipboardImageBytes caps a PNG payload written by WriteClipboardImage.
	maxClipboardImageBytes = 64 << 20
)

func validateClipboardImage(png []byte) error {
	if len(png) == 0 || len(png) > maxClipboardImageBytes {
		return errors.New("darwin: clipboard image empty or too large")
	}
	return nil
}
