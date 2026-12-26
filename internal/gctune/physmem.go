package gctune

import "browser/internal/iosenv"

// PhysicalMemory returns the machine's memory in bytes (0 if unknown),
// for budgets that scale with it (engine/bfbudget.go, engine/membudget.go).
// On iOS (internal/iosenv), host RAM is never used: it returns the
// clamped app memory limit from the shell (falling back to
// iosDefaultLimit before OmbrineStart).
func PhysicalMemory() int64 {
	if iosenv.Active() {
		_, hard := iosLimitPair(iosenv.MemLimitBytes())
		return hard
	}
	return physicalMemory()
}
