package windows

import (
	"time"

	"browser/platform/internal/audiobuf"
)

// WASAPI shared-mode buffer sizing helpers (portable so they are
// unit-tested on every OS). Low target latencies (e.g. 20 ms for
// real-time calls) use a shorter endpoint buffer, silence fill and ring
// floor so total buffering stays near TargetLatency instead of being
// inflated to 50 ms.

const (
	wasapiLowLatencyThreshold = 60 * time.Millisecond
	wasapiMinDevBuf           = 10 * time.Millisecond
	wasapiDefaultMinDevBuf    = 30 * time.Millisecond
	wasapiMaxDevBuf           = 200 * time.Millisecond
)

// wasapiDevBufDuration returns the endpoint buffer duration passed to
// IAudioClient::Initialize for a clamped TargetLatency.
func wasapiDevBufDuration(target time.Duration) time.Duration {
	if target <= wasapiLowLatencyThreshold {
		return min(max(target/2, wasapiMinDevBuf), wasapiMaxDevBuf)
	}
	return min(max(target/3, wasapiDefaultMinDevBuf), wasapiMaxDevBuf)
}

// wasapiRingDuration returns the Go-side ring duration given the target
// latency, the actual endpoint buffer duration granted by WASAPI, and
// the device period.
func wasapiRingDuration(target, actualDevBuf, period time.Duration) time.Duration {
	floor := 20 * time.Millisecond
	if target <= 40*time.Millisecond {
		floor = min(max(period, 10*time.Millisecond), 20*time.Millisecond)
	}
	return max(target-actualDevBuf, floor)
}

// wasapiMinFill returns the minimum frames kept queued in the endpoint
// buffer while playing (padded with silence on underrun).
func wasapiMinFill(target, period time.Duration, rate, bufFr int) int {
	want := 2 * period
	if target <= 30*time.Millisecond {
		want = period
	}
	return min(audiobuf.Frames(want, rate), bufFr)
}
