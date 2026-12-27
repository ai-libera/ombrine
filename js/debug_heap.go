package js

import "time"

// HeapSummary counts reachable values without retaining them. Arrays and
// functions are included in Objects. Partial walks report lower bounds.
type HeapSummary struct {
	Bytes                               int64
	Objects, Arrays, Functions, Strings int
	Complete                            bool
	// Buffers is always a sample, even for complete counts.
	Buffers []HeapBuffer
}

// DebugHeap runs on the runtime loop between tasks. Use a separate walker
// so an inspection never resets the runtime's memory-limit accounting.
func (rt *Runtime) DebugHeap() HeapSummary {
	start := time.Now()
	// Reserve most of the existing snapshot budget for the summary.
	h := HeapSummary{Buffers: rt.heapBuffers(start.Add(10 * time.Millisecond))}
	w := newMemWalker(rt)
	w.summary = &h
	n, done, ok := w.run(start.Add(100 * time.Millisecond))
	h.Complete = done && ok
	if h.Complete {
		h.Bytes = n
	} else {
		h.Bytes = w.total
	}
	return h
}
