package darwin

import "testing"

func TestValidateClipboardImage(t *testing.T) {
	if err := validateClipboardImage(nil); err == nil {
		t.Fatal("nil image accepted")
	}
	if err := validateClipboardImage([]byte{}); err == nil {
		t.Fatal("empty image accepted")
	}
	if err := validateClipboardImage([]byte("\x89PNG\r\n\x1a\n")); err != nil {
		t.Fatalf("valid payload rejected: %v", err)
	}
}
