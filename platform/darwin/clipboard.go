package darwin

import (
	"errors"
	"time"
)

const (
	// maxClipboardImageBytes caps a PNG payload written by WriteClipboardImage.
	maxClipboardImageBytes = 64 << 20

	audioNumBuffers = 3
)

func validateClipboardImage(png []byte) error {
	if len(png) == 0 || len(png) > maxClipboardImageBytes {
		return errors.New("darwin: clipboard image empty or too large")
	}
	return nil
}

// audioQueueBufferPlan sizes the per-buffer duration, underrun silence
// chunk and Go-side ring for an output AudioQueue. Low target latencies
// (e.g. 20 ms for real-time calls) use 5 ms buffers and a 5 ms ring so
// total buffering stays near TargetLatency instead of being inflated to
// 50 ms; normal latencies (100 ms) keep the 20 ms buffer / 40 ms ring
// split.
func audioQueueBufferPlan(target time.Duration) (bufDur, silDur, ringDur time.Duration) {
	bufDur = min(max(target/5, 5*time.Millisecond), 50*time.Millisecond)
	silDur = min(bufDur, 10*time.Millisecond)
	minRing := 2 * bufDur
	if target <= 40*time.Millisecond {
		minRing = bufDur
	}
	ringDur = max(target-audioNumBuffers*bufDur, minRing)
	return bufDur, silDur, ringDur
}
