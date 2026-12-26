package darwin

import (
	"testing"
	"time"
)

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

func TestAudioQueueLowLatencyBufferPlan(t *testing.T) {
	// 20 ms real-time call target: 3*5ms + 5ms = 20 ms (was 50 ms before).
	buf20, sil20, ring20 := audioQueueBufferPlan(20 * time.Millisecond)
	total20 := audioNumBuffers*buf20 + ring20
	if buf20 != 5*time.Millisecond || sil20 != 5*time.Millisecond || total20 != 20*time.Millisecond {
		t.Fatalf("20ms plan = buf %v sil %v ring %v (total %v), want 5ms / 5ms / 5ms (20ms)",
			buf20, sil20, ring20, total20)
	}

	// Default 100 ms playback target stays unchanged: 3*20ms + 40ms = 100 ms.
	buf100, sil100, ring100 := audioQueueBufferPlan(100 * time.Millisecond)
	total100 := audioNumBuffers*buf100 + ring100
	if buf100 != 20*time.Millisecond || sil100 != 10*time.Millisecond || total100 != 100*time.Millisecond {
		t.Fatalf("100ms plan = buf %v sil %v ring %v (total %v), want 20ms / 10ms / 40ms (100ms)",
			buf100, sil100, ring100, total100)
	}
}
