package imagecodec_test

import (
	"bytes"
	"errors"
	"testing"

	"browser/imagecodec"
)

// Header inspection and actual decode must agree at the inclusive pixel
// and input-byte boundaries; callers reserve storage from the header.
func TestFrontierImageLimitEdges(t *testing.T) {
	data := encodeFlatPNG(t, 3, 2)
	for _, entry := range []string{"info", "bytes", "reader", "animation"} {
		for _, over := range []bool{false, true} {
			for _, dimension := range []string{"pixels", "input", "dimension"} {
				name := entry + "/" + dimension
				if over {
					name += "/over"
				} else {
					name += "/exact"
				}
				t.Run(name, func(t *testing.T) {
					l := imagecodec.Limits{MaxPixels: 6, MaxInputBytes: int64(len(data)), MaxWidth: 3, MaxHeight: 2, MaxTotalFramePixels: 6}
					if over {
						switch dimension {
						case "pixels":
							l.MaxPixels--
						case "input":
							l.MaxInputBytes--
						case "dimension":
							l.MaxWidth--
						}
					}
					o := imagecodec.Options{Limits: l}
					var err error
					switch entry {
					case "info":
						_, err = imagecodec.DecodeInfo(data, o)
					case "bytes":
						_, _, err = imagecodec.DecodeBytes(data, o)
					case "reader":
						_, _, err = imagecodec.Decode(bytes.NewReader(data), l)
					case "animation":
						_, _, err = imagecodec.DecodeAllBytes(data, o)
					}
					if over && !errors.Is(err, imagecodec.ErrLimit) {
						t.Fatalf("over limit: %v", err)
					}
					if !over && err != nil {
						t.Fatalf("exact limit: %v", err)
					}
				})
			}
		}
	}
}
