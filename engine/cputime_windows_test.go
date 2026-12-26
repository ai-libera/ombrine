package engine

import "time"

// Pipeline benchmarks report zero CPU time where getrusage is unavailable.
func cpuTime() time.Duration { return 0 }
