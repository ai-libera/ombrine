//go:build (!linux || android) && !windows

package netcost

import "context"

func desktopMetered(context.Context) bool { return false }
