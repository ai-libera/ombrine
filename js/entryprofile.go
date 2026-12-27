package js

// SetEntryProfiler installs a loop-only observer for entries into the
// bytecode interpreter (including callbacks from native functions). The
// observer may return a function to run at exit. Neither may reenter JS.
func (rt *Runtime) SetEntryProfiler(begin func(function string) func()) {
	rt.entryProfiler = begin
}
