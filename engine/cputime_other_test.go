//go:build !unix && !js

package engine

import "time"

// cpuTime: no getrusage outside Unix (Windows, plan9, wasip1); benchmarks report 0 cpu-ns/op.
func cpuTime() time.Duration { return 0 }
