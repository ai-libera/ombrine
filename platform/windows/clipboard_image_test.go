package windows

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"testing"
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
